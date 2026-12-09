// Copyright 2026 Institute of the Czech National Corpus,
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
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/czcorpus/klogproc-core/storage"
)

// TestWorklogUpdateFileInfoIsVisibleImmediately reproduces the scenario from
// watchdog.go's per-tick flow: a confirm-listener calls UpdateFileInfo and,
// once it returns, a subsequent GetData() for the same file must already
// see it. Before the fix, UpdateFileInfo returned as soon as the request
// was handed off to goReadRequests, not once it was applied to w.rec, so a
// GetData() right after could still observe the previous (stale) position.
// Background "noise" updates for other files widen that handoff window by
// keeping goReadRequests busy, similar to watching many log files at once.
func TestWorklogUpdateFileInfoIsVisibleImmediately(t *testing.T) {
	dir := worklogTestDir(t)
	w := NewWorklog(dir, "test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := w.Init(ctx); err != nil {
		t.Fatalf("failed to init worklog: %v", err)
	}

	const filePath = "kontext@/var/log/test.log"

	noiseCtx, stopNoise := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			other := fmt.Sprintf("kontext@/var/log/other-%d.log", i)
			var seek int64
			for {
				select {
				case <-noiseCtx.Done():
					return
				default:
				}
				seek += 10
				w.UpdateFileInfo(other, storage.LogRange{
					Inode: 1, SeekStart: seek - 10, SeekEnd: seek, Written: true,
				})
			}
		}(i)
	}

	for i := int64(1); i <= 2000; i++ {
		pos := storage.LogRange{Inode: 1, SeekStart: (i - 1) * 10, SeekEnd: i * 10, Written: true}
		w.UpdateFileInfo(filePath, pos)
		got := w.GetData(filePath)
		if got.SeekEnd != pos.SeekEnd {
			t.Fatalf(
				"stale read right after UpdateFileInfo: want SeekEnd=%d, got %d (iteration %d)",
				pos.SeekEnd, got.SeekEnd, i,
			)
		}
	}

	stopNoise()
	wg.Wait()
}

// worklogTestDir creates a temporary directory for a worklog. We cannot
// use t.TempDir() as worklog's autosave goroutine may still write the file
// (asynchronously, after context cancellation) during the test cleanup.
func worklogTestDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "klogproc-worklog-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

type dummyProcessor struct {
	FileTailProcessor
	appType  string
	filePath string
}

func (p dummyProcessor) AppType() string  { return p.appType }
func (p dummyProcessor) FilePath() string { return p.filePath }

// TestWorklogMultipleReadersOfSameFile makes sure that two readers (apps)
// reading the same file keep independent positions, also across save/reload.
func TestWorklogMultipleReadersOfSameFile(t *testing.T) {
	dir := worklogTestDir(t)
	const logPath = "/var/log/shared.log"
	idA := ReaderID(dummyProcessor{appType: "kontext", filePath: logPath})
	idB := ReaderID(dummyProcessor{appType: "timeline", filePath: logPath})
	if idA == idB {
		t.Fatalf("reader IDs must differ, got %s", idA)
	}

	ctx, cancel := context.WithCancel(context.Background())
	w := NewWorklog(dir, "test")
	if err := w.Init(ctx); err != nil {
		t.Fatalf("failed to init worklog: %v", err)
	}
	posA := storage.LogRange{Inode: 7, SeekStart: 100, SeekEnd: 150, Written: true}
	posB := storage.LogRange{Inode: 7, SeekStart: 10, SeekEnd: 20, Written: true}
	w.UpdateFileInfo(idA, posA)
	w.UpdateFileInfo(idB, posB)
	if got := w.GetData(idA); got != posA {
		t.Fatalf("reader A: want %v, got %v", posA, got)
	}
	if got := w.GetData(idB); got != posB {
		t.Fatalf("reader B: want %v, got %v", posB, got)
	}
	if err := w.save(); err != nil {
		t.Fatalf("failed to save worklog: %v", err)
	}
	cancel()

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	w2 := NewWorklog(dir, "test")
	if err := w2.Init(ctx2); err != nil {
		t.Fatalf("failed to re-init worklog: %v", err)
	}
	if got := w2.GetData(idA); got != posA {
		t.Fatalf("reloaded reader A: want %v, got %v", posA, got)
	}
	if got := w2.GetData(idB); got != posB {
		t.Fatalf("reloaded reader B: want %v, got %v", posB, got)
	}
}

// TestWorklogDropsLegacyKeys tests that records keyed by plain file path
// (older worklog format) are ignored on load.
func TestWorklogDropsLegacyKeys(t *testing.T) {
	dir := worklogTestDir(t)
	data := `{"/var/log/legacy.log":{"inode":5,"seekStart":0,"seekEnd":30,"written":true},` +
		`"kontext@/var/log/legacy.log":{"inode":5,"seekStart":30,"seekEnd":60,"written":true}}`
	if err := os.WriteFile(filepath.Join(dir, "test.json"), []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := NewWorklog(dir, "test")
	if err := w.Init(ctx); err != nil {
		t.Fatalf("failed to init worklog: %v", err)
	}
	if got := w.GetData("/var/log/legacy.log"); got.Inode != -1 {
		t.Fatalf("legacy record should be dropped, got %v", got)
	}
	if got := w.GetData("kontext@/var/log/legacy.log"); got.Inode != 5 || got.SeekEnd != 60 {
		t.Fatalf("reader record should be kept, got %v", got)
	}
}
