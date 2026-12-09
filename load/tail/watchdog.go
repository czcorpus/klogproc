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
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/czcorpus/klogproc-core/logbuffer"
	"github.com/czcorpus/klogproc-core/save"
	"github.com/czcorpus/klogproc-core/storage"

	"github.com/czcorpus/cnc-gokit/fs"
	"github.com/rs/zerolog/log"
)

const (
	defaultTickerIntervalSecs        = 60
	defaultAlarmMaxLogInactivitySecs = 3600 * 20
)

// FileConf represents a configuration for a single
// log file to be watched
type FileConf struct {
	Path    string `json:"path"`
	AppType string `json:"appType"`
	// Version represents a major and minor version signature as used in semantic versioning
	// (e.g. 0.15, 1.2)
	Version             string                `json:"version"`
	Buffer              *logbuffer.BufferConf `json:"buffer"`
	ScriptPath          string                `json:"scriptPath"`
	InactivitySecsAlarm int                   `json:"inactivitySecsAlarm"`
}

func (fc *FileConf) GetAppType() string {
	return fc.AppType
}

func (fc *FileConf) GetVersion() string {
	return fc.Version
}

func (fc *FileConf) GetBuffer() *logbuffer.BufferConf {
	return fc.Buffer
}

func (fc *FileConf) GetScriptPath() string {
	return fc.ScriptPath
}

func (fc *FileConf) GetPath() string {
	return fc.Path
}

// ReaderID returns an identifier of a reader configured by this FileConf.
// It is the same value as ReaderID(processor) for a processor created
// from this configuration.
func (fc *FileConf) ReaderID() string {
	return fc.AppType + readerIDSeparator + filepath.Clean(fc.Path)
}

// BufferStateID returns an identifier for the log buffer's persistent state.
// For a shared buffer, the buffer ID is used (all the readers share the state),
// otherwise, the reader ID is used (multiple readers of the same file have
// their own buffers).
func (fc *FileConf) BufferStateID() string {
	if fc.Buffer != nil && fc.Buffer.IsShared() {
		return "buffer:" + fc.Buffer.ID
	}
	return fc.ReaderID()
}

func (fc *FileConf) Validate() error {
	if pathExists := fs.PathExists(fc.Path); !pathExists {
		return fmt.Errorf("failed to validate FileConf for %s - path does not exist	", fc.Path)
	}
	if fc.Buffer != nil && !fc.Buffer.IsReference() {
		if err := fc.Buffer.Validate(); err != nil {
			return fmt.Errorf("failed to validate FileConf for %s: %w", fc.Path, err)
		}
	}
	if fc.InactivitySecsAlarm == 0 {
		log.Warn().
			Str("appType", fc.AppType).
			Str("file", fc.Path).
			Int("default", defaultTickerIntervalSecs).
			Msg("inactivitySecsAlarm not set, using default")
		fc.InactivitySecsAlarm = defaultAlarmMaxLogInactivitySecs
	}
	return nil
}

// Conf wraps all the configuration for the 'tail' function
type Conf struct {
	IntervalSecs          int        `json:"intervalSecs"`
	MaxLinesPerCheck      int        `json:"maxLinesPerCheck"`
	WorklogDir            string     `json:"worklogDir"`
	LogBufferStateDir     string     `json:"logBufferStateDir"`
	Files                 []FileConf `json:"files"`
	NumErrorsAlarm        int        `json:"numErrorsAlarm"`
	ErrCountTimeRangeSecs int        `json:"errCountTimeRangeSecs"`
}

func (conf *Conf) WatchedFiles() []string {
	ans := make([]string, len(conf.Files))
	for i, v := range conf.Files {
		ans[i] = v.Path
	}
	return ans
}

func (conf *Conf) GetInactivityAlarmLimits() map[string]int {
	ans := make(map[string]int)
	for _, item := range conf.Files {
		ans[item.Path] = item.InactivitySecsAlarm
	}
	return ans
}

// FullFiles provides a slice of `FileConf` where items which
// have originally only Buffer.ID configured, are upgraded to contain
// full buffer configuration. This solves situations where user wants
// to share buffer between file processors and the buffer is configured
// only for one of the processors (which is reasonable as
// otherwise, there would be quite lot of rendundant conf. data)
func (conf *Conf) FullFiles() ([]FileConf, error) {
	buffConfs := make(map[string]*logbuffer.BufferConf)
	for _, v := range conf.Files {
		if v.Buffer != nil && v.Buffer.HasConfiguredBufferProcessing() && v.Buffer.IsShared() {
			buffConfs[v.Buffer.ID] = v.Buffer
		}
	}
	ans := make([]FileConf, len(conf.Files))
	for i, v := range conf.Files {
		ans[i] = v
		if v.Buffer != nil && v.Buffer.IsShared() && !v.Buffer.HasConfiguredBufferProcessing() {
			conf, ok := buffConfs[v.Buffer.ID]
			if !ok {
				return []FileConf{}, fmt.Errorf(
					"invalid shared buffer ID %s - full conf. not found", v.Buffer.ID)
			}
			ans[i].Buffer = conf
		}
	}
	return ans, nil
}

func (conf *Conf) RequiresMailConfiguration() bool {
	return conf.NumErrorsAlarm > 0 && conf.ErrCountTimeRangeSecs > 0
}

func (conf *Conf) Validate() error {
	if conf.IntervalSecs < 10 {
		return errors.New("logTail.intervalSecs must be at least 10")
	}
	if conf.MaxLinesPerCheck < conf.IntervalSecs*100 {
		return errors.New("logTail.maxLinesPerCheck must be at least logTail.intervalSecs * 100")
	}
	isd, err := fs.IsDir(conf.WorklogDir)
	if err != nil {
		return fmt.Errorf("logTail.worklogDir failed to validate: %w", err)
	}
	if !isd {
		return fmt.Errorf("logTail.worklogDir does not refer to a file")
	}
	isd, err = fs.IsDir(conf.LogBufferStateDir)
	if err != nil {
		return fmt.Errorf("logTail.logBufferStateDir failed to validate: %w", err)
	}
	if !isd {
		return errors.New("logTail.logBufferStateDir does not seem to be a directory")
	}
	for _, fc := range conf.Files {
		if err := fc.Validate(); err != nil {
			return fmt.Errorf("logTail.files validation error: %w", err)
		}
	}
	return nil
}

type LineProcConfirmChan chan interface{}

// LogDataWriter represents a per-check scoped instance
// for writing converted logs to respective databases.
// I.e. in case checks overlap due to a too long processing
// in the previous check, both runs can independently write
// their data.
type LogDataWriter struct {
	Elastic chan *storage.BoundOutputRecord
	Ignored chan save.IgnoredItemMsg
}

// FileTailProcessor specifies an object which is able to utilize all
// the "events" watchdog provides when processing a file tail for
// a concrete appType
type FileTailProcessor interface {
	AppType() string
	FilePath() string
	MaxLinesPerCheck() int
	CheckIntervalSecs() int

	// OnCheckStart marks start of logged file check
	// it returns a writer for storing converted adata
	// and also a channel where confirmations of writes
	// are sent.
	OnCheckStart() (LineProcConfirmChan, *LogDataWriter)

	// OnEntry is called on each processed line
	OnEntry(writer *LogDataWriter, item string, logPosition storage.LogRange)

	// OnCheckStop marks the end of the single file check
	OnCheckStop(writer *LogDataWriter)
	OnQuit()
}

func initReaders(processors []FileTailProcessor, worklog *Worklog) ([]*FileTailReader, error) {
	readers := make([]*FileTailReader, len(processors))
	usedIDs := make(map[string]bool)
	for i, processor := range processors {
		rdrID := ReaderID(processor)
		if usedIDs[rdrID] {
			return readers, fmt.Errorf(
				"duplicate tail reader %s (the same appType reads the same file more than once)", rdrID)
		}
		usedIDs[rdrID] = true
		wlItem := worklog.GetData(rdrID)
		log.Info().Msgf("Found log file %s", processor.FilePath())
		if wlItem.Inode > -1 {
			log.Info().Msgf("Found worklog for %s: %v", rdrID, wlItem)

		} else {
			log.Warn().Msgf("no worklog for %s - creating a new one...", rdrID)
			inode, err := worklog.ResetFile(rdrID, processor.FilePath())
			if err != nil {
				return readers, err
			}
			log.Info().Msgf("... added a worklog record for %s, inode: %d", rdrID, inode)
		}
		rdr, err := NewReader(
			processor,
			worklog.GetData(rdrID),
		)
		if err != nil {
			return readers, err
		}
		readers[i] = rdr
	}
	return readers, nil
}

// GoRun starts the process of (multiple) log watching
func GoRun(
	ctx context.Context,
	conf *Conf,
	processors []FileTailProcessor,
	worklogReset bool,
) <-chan error {
	errChan := make(chan error, 1)
	go func() {
		defer close(errChan)
		tickerInterval := time.Duration(conf.IntervalSecs)
		if tickerInterval == 0 {
			log.Warn().Msgf("intervalSecs for tail mode not set, using default %ds", defaultTickerIntervalSecs)
			tickerInterval = time.Duration(defaultTickerIntervalSecs)

		} else {
			log.Info().Msgf("configured to check for file changes every %d second(s)", tickerInterval)
		}
		ticker := time.NewTicker(tickerInterval * time.Second)

		sum := sha1.New()
		for _, v := range conf.Files {
			// note: worklog records are per reader (appType + path),
			// so the worklog file identity reflects that too
			if _, err := sum.Write([]byte(v.AppType + readerIDSeparator + v.Path)); err != nil {
				log.Error().Err(err).Send()
				errChan <- err
				return
			}
		}
		worklog := NewWorklog(conf.WorklogDir, hex.EncodeToString(sum.Sum(nil)[:8]))
		if worklogReset {
			log.Warn().Str("worklogPath", worklog.storeFilePath).Msg("reset worklog")
			err := worklog.Reset()
			if err != nil {
				log.Fatal().Msgf("unable to initialize worklog: %s", err)
			}
		}

		var readers []*FileTailReader
		err := worklog.Init(ctx)
		if err != nil {
			log.Error().Err(err).Send()
			errChan <- err

		} else {
			readers, err = initReaders(processors, worklog)
			if err != nil {
				log.Error().Err(err).Send()
				errChan <- err
			}
		}

		for {
			select {
			case <-ticker.C:
				var wg sync.WaitGroup
				wg.Add(len(readers))
				for _, reader := range readers {
					go func(ctx2 context.Context, rdr *FileTailReader) {
						rdrID := ReaderID(rdr.Processor())
						actionChan, writer := rdr.Processor().OnCheckStart()
						go func(ctx3 context.Context) {
							for {
								select {
								case action, ok := <-actionChan:
									if !ok {
										wg.Done()
										return
									}
									switch tAction := action.(type) {
									case save.ConfirmMsg:
										if tAction.Error != nil {
											log.Error().Err(tAction.Error).Msg("Failed to write data to one of target databases")
										}
										worklog.UpdateFileInfo(rdrID, tAction.Position)
									case save.IgnoredItemMsg:
										worklog.UpdateFileInfo(rdrID, tAction.Position)
									}
								case <-ctx.Done():
									log.Warn().
										Str("logPath", rdr.filePath).
										Str("appType", rdr.AppType()).
										Msg("stopped listening for data from a log")
									wg.Done()
									return
								}
							}
						}(ctx2)
						prevPos := worklog.GetData(rdrID)
						rdr.ApplyNewContent(ctx2, rdr.Processor(), writer, prevPos)
						rdr.Processor().OnCheckStop(writer)
					}(ctx, reader)
				}
				wg.Wait()

			case <-ctx.Done():
				log.Warn().Msg("tail processing cancelled due to a cancellation")
				return
			}
		}
	}()
	return errChan
}
