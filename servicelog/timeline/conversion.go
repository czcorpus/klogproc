// Copyright 2026 Tomas Machalek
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

package timeline

import (
	"time"

	"github.com/czcorpus/klogproc-core/storage"
	timelineCore "github.com/czcorpus/klogproc-core/storage/timeline"
)

// Transformer converts MQuery log records produced by Timeline
// into Timeline action records (see grouping.go for details).
type Transformer struct {
	grouper *grouper
}

func (t *Transformer) AppType() string {
	return storage.AppTypeTimeline
}

func (t *Transformer) HistoryLookupItems() int {
	return 0
}

// Preprocess assigns the record to a Timeline action group.
func (t *Transformer) Preprocess(
	rec storage.InputRecord, prevRecs storage.ServiceLogBuffer,
) ([]storage.InputRecord, error) {
	tRec, ok := rec.(*InputRecord)
	if !ok {
		panic(storage.ErrFailedTypeAssertion)
	}
	if !t.grouper.add(tRec) {
		return []storage.InputRecord{}, nil
	}
	return []storage.InputRecord{tRec}, nil
}

// Transform creates an action record out of a preprocessed MQuery record.
// Records belonging to the same action get the same ID so they overwrite
// each other in the storage.
func (t *Transformer) Transform(
	logRecord storage.InputRecord,
) (storage.OutputRecord, error) {
	tRec, ok := logRecord.(*InputRecord)
	if !ok {
		panic(storage.ErrFailedTypeAssertion)
	}
	if tRec.group == nil { // record skipped preprocessing - make it a single-request group
		newGrouper(0).add(tRec)
	}
	grp := tRec.group
	out := &timelineCore.OutputRecord{
		ID:                 grp.ID,
		Type:               t.AppType(),
		IPAddress:          tRec.ClientIP,
		UserAgent:          tRec.GetUserAgent(),
		IsQuery:            true,
		Action:             grp.Action,
		NumRequests:        grp.NumRequests,
		NumDistinctQueries: grp.NumDistinctQueries,
		Corpora:            grp.Corpora,
		ProcTime:           grp.ProcTime,
		Query:              grp.Query,
	}
	if grp.ErrorMessage != "" {
		out.Error = &storage.ErrorRecord{Name: grp.ErrorMessage}
	}
	out.SetTime(grp.Datetime)
	return out, nil
}

// NewTransformer creates a new Timeline transformer.
// If maxGap <= 0, DefaultMaxGap is used.
func NewTransformer(maxGap time.Duration) *Transformer {
	if maxGap <= 0 {
		maxGap = DefaultMaxGap
	}
	return &Transformer{grouper: newGrouper(maxGap)}
}
