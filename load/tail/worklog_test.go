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
	dir := t.TempDir()
	w := NewWorklog(dir, "test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := w.Init(ctx); err != nil {
		t.Fatalf("failed to init worklog: %v", err)
	}

	const filePath = "/var/log/test.log"

	noiseCtx, stopNoise := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			other := fmt.Sprintf("/var/log/other-%d.log", i)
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
