// Copyright 2019 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2019 Institute of the Czech National Corpus,
//                Faculty of Arts, Charles University
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package tail

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"klogproc/fsop"

	"github.com/czcorpus/cnc-gokit/collections"
	"github.com/czcorpus/cnc-gokit/fs"
	"github.com/czcorpus/klogproc-core/storage"

	"github.com/rs/zerolog/log"
)

const (
	worklogAutosaveInterval = 30 * time.Second
)

// WorklogRecord provides log reading position info for all configured apps
type WorklogRecord = map[string]storage.LogRange

// Worklog provides functions to store/retrieve information about
// file reading operations to be able to continue in case of an
// interruption/error. Worklog can handle incoming status updates
// even if they arrive out of order - which is rather a typical
// situation (e.g. ignored lines are confirmed sooner that the ones
// send to Elastic).
type Worklog struct {
	rec            *collections.ConcurrentMap[string, storage.LogRange]
	updMutex       sync.Mutex
	storeFilePath  string
	backupFilePath string
	initialized    bool
}

// Init initializes the worklog. It must be called before any other
// operation.
func (w *Worklog) Init(ctx context.Context) error {
	if w.initialized {
		panic("Worklog already initialized")
	}
	var err error
	if w.storeFilePath == "" {
		return fmt.Errorf("failed to initialize tail worklog - no path specified")
	}
	log.Info().Msgf("Initializing worklog %s", w.storeFilePath)
	isf, err := fs.IsFile(w.storeFilePath)
	if err != nil {
		return fmt.Errorf("failed to initialize tail worklog: %w", err)
	}
	if isf {
		wlData, err := os.ReadFile(w.storeFilePath)
		if err != nil {
			return err
		}

		if len(wlData) > 0 {
			log.Info().Msg("Found worklog file")
			var err error
			w.rec, err = collections.NewConcurrentMapFromJSON[string, storage.LogRange](wlData)
			if err != nil {
				return fmt.Errorf("failed to initialize tail worklog: %w", err)
			}
		}
	}
	w.initialized = true
	w.goAutosave(ctx)
	return nil
}

func (w *Worklog) Reset() error {
	ex, err := fs.IsFile(w.storeFilePath)
	if err != nil {
		return fmt.Errorf("cannot reset worklog: %w", err)
	}
	if ex {
		return os.Truncate(w.storeFilePath, 0)
	}
	return nil
}

func (w *Worklog) goAutosave(ctx context.Context) {
	ticker := time.NewTicker(worklogAutosaveInterval)
	go func() {
		for {
			select {
			case <-ticker.C:
				if err := w.save(); err != nil {
					log.Error().Err(err).Msg("failed to autosave worklog")
				}
			case <-ctx.Done():
				log.Warn().Msg("worklog saving and closing due to cancellation")
				if err := w.save(); err != nil {
					log.Error().Err(err).Msg("failed to save worklog")
				}
				return
			}
		}
	}()
}

// shouldReplace decides whether an incoming log range should replace
// the current one.
// In general, the order of inserted chunks can be different from their
// original position in a log file, we cannot just write any file seek
// position we get - we must always compare with the farthest written
// position.
// rules for worklog update:
//  1. if inodes differ then write the new record
//  2. non-written incoming item always overwrites a written one (to make sure we try
//     again from its position)
//  3. non-written incoming rewrites the current written no matter how old it is
//  4. written incoming item can fix current non-written if its older or of the
//     same age
//  5. if both are written then only more recent (higher seek) can overwrite
//     the current one
func shouldReplace(curr, incoming storage.LogRange) bool {
	return curr.Inode != incoming.Inode ||
		!curr.Written && curr.SeekStart >= incoming.SeekStart ||
		curr.Written && incoming.SeekEnd >= curr.SeekEnd ||
		!incoming.Written && (curr.Written || incoming.SeekEnd < curr.SeekEnd)
}

// applyUpdate synchronously applies an update request to the worklog.
// Once it returns, the change is visible via GetData.
func (w *Worklog) applyUpdate(filePath string, value storage.LogRange) {
	w.updMutex.Lock()
	defer w.updMutex.Unlock()
	curr := w.rec.Get(filePath)
	if curr.Inode != value.Inode {
		log.Warn().
			Str("file", filePath).
			Int64("currInode", curr.Inode).
			Int64("newInode", value.Inode).
			Msgf("inode of a processed log file has changed - switching")
	}
	if shouldReplace(curr, value) {
		w.rec.Set(filePath, value)
	}
}

// Close cleans up worklog for safe exit
func (w *Worklog) Close() {
	w.save()
	w.initialized = false
}

// save stores worklog's state to a configured file.
// It is called automatically after each log update
// request is processed.
func (w *Worklog) save() error {
	isf, err := fs.IsFile(w.storeFilePath)
	if err != nil {
		return fmt.Errorf("failed to save worklog: %w", err)
	}
	if isf {
		backup, err := os.OpenFile(w.backupFilePath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0644)
		if err != nil {
			return fmt.Errorf("failed to save worklog: %w", err)
		}
		f0, err := os.Open(w.storeFilePath)
		if err != nil {
			backup.Close()
			return fmt.Errorf("failed to save worklog: %w", err)
		}
		_, err = io.Copy(backup, f0)
		f0.Close()
		backup.Close()
		if err != nil {
			return fmt.Errorf("failed to save worklog: %w", err)
		}
	}

	f1, err := os.OpenFile(w.storeFilePath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0644)
	if err != nil {
		return fmt.Errorf("failed to save worklog: %w", err)
	}
	defer f1.Close()
	data, err := json.Marshal(w.rec)
	if err != nil {
		return err
	}
	_, err = f1.Write(data)
	if err != nil {
		return err
	}
	return nil
}

// UpdateFileInfo adds individual app reading position info. Please
// note that this does not save the worklog.
func (w *Worklog) UpdateFileInfo(filePath string, logPosition storage.LogRange) {
	w.applyUpdate(filePath, logPosition)
}

// ResetFile sets a zero seek and line for a new or an existing file.
// Returns an inode of a respective file and a possible error
func (w *Worklog) ResetFile(filePath string) (int64, error) {
	inode, _, err := fsop.GetFileProps(filePath)
	if err != nil {
		return -1, err
	}
	w.applyUpdate(filePath, storage.LogRange{
		Inode:     inode,
		SeekStart: 0,
		SeekEnd:   0,
		Written:   true, // otherwise update request won't be accepted
	})
	return inode, nil
}

// GetData retrieves reading info for a provided app
func (w *Worklog) GetData(filePath string) storage.LogRange {
	v, ok := w.rec.GetWithTest(filePath)
	if ok {
		return v
	}
	return storage.LogRange{Inode: -1, SeekStart: 0, SeekEnd: 0}
}

// NewWorklog creates a new Worklog instance. Please note that
// Init() must be called before you can begin using the worklog.
func NewWorklog(path, instanceID string) *Worklog {

	return &Worklog{
		storeFilePath:  filepath.Join(path, instanceID+".json"),
		backupFilePath: filepath.Join(path, instanceID+".json.bak"),
		rec:            collections.NewConcurrentMap[string, storage.LogRange](),
	}
}
