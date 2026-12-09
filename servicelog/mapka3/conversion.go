// Copyright 2020 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2020 Institute of the Czech National Corpus,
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

package mapka3

import (
	"github.com/czcorpus/klogproc-core/analysis/clustering"
	"github.com/czcorpus/klogproc-core/logbuffer"
	"github.com/czcorpus/klogproc-core/storage"
	mapka3Core "github.com/czcorpus/klogproc-core/storage/mapka3"
)

// Transformer converts a source log object into a destination one
type Transformer struct {
	bufferConf     *logbuffer.BufferConf
	analyzer       storage.Preprocessor
	anonymousUsers []int
}

func (t *Transformer) AppType() string {
	return storage.AppTypeMapka
}

// Transform creates a new OutputRecord out of an existing InputRecord
func (t *Transformer) Transform(
	logRecord storage.InputRecord,
) (storage.OutputRecord, error) {
	tLogRecord, ok := logRecord.(*InputRecord)
	if !ok {
		panic(storage.ErrFailedTypeAssertion)
	}
	r := &mapka3Core.OutputRecord{
		Type:      t.AppType(),
		IPAddress: tLogRecord.GetClientIP().String(),
		UserAgent: tLogRecord.GetUserAgent(),
		IsAnonymous: tLogRecord.Extra.UserID == "" ||
			storage.UserBelongsToList(tLogRecord.Extra.UserID, t.anonymousUsers),
		Action:      "interaction",
		UserID:      tLogRecord.Extra.UserID,
		ClusterSize: tLogRecord.clusterSize,
	}
	if r.ClusterSize > 0 {
		r.IsQuery = true
	}
	r.SetTime(tLogRecord.GetTime())
	r.ID = r.GenerateDeterministicID()
	return r, nil
}

func (t *Transformer) HistoryLookupItems() int {
	if t.bufferConf == nil {
		return 0
	}
	return t.bufferConf.HistoryLookupItems
}

func (t *Transformer) Preprocess(
	rec storage.InputRecord,
	prevRecs storage.ServiceLogBuffer,
) ([]storage.InputRecord, error) {
	return t.analyzer.Preprocess(rec, prevRecs), nil
}

// pageLoadRequests describes requests Mapka sends when the map is loaded
// (with no user interaction). A session consisting only of these requests
// is not reported as a query.
var pageLoadRequests = map[string]int{"Marker": 3, "Polygon": 1}

// isPageLoadOnly tests whether a session's requests (message => count)
// are just the ones produced by the map's initial load.
func isPageLoadOnly(kinds map[string]int) bool {
	if len(kinds) != len(pageLoadRequests) {
		return false
	}
	for k, v := range pageLoadRequests {
		if kinds[k] != v {
			return false
		}
	}
	return true
}

// NewTransformer is a default constructor for the Transformer.
// Records are clustered incrementally (see clustering.IncrementalAnalyzer):
// each record produces an "interaction" record and once a client's session
// is large enough, the session's first record is re-emitted as a query
// (`isQuery: true`, `clusterSize`) - always with the same ID so the storage
// keeps only the last version.
// Sessions consisting only of the map's initial load requests are not
// reported as queries.
func NewTransformer(
	bufferConf *logbuffer.BufferConf,
	anonymousUsers []int,
) *Transformer {
	return &Transformer{
		bufferConf:     bufferConf,
		anonymousUsers: anonymousUsers,
		analyzer: clustering.NewIncrementalAnalyzer(
			storage.AppTypeMapka,
			bufferConf,
			clustering.WithClusterFilter(clustering.ClusterFilter{
				MemberKind: func(rec storage.InputRecord) string {
					return rec.(*InputRecord).Message
				},
				Accept: func(kinds map[string]int) bool {
					return !isPageLoadOnly(kinds)
				},
			}),
		),
	}
}
