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

package mapka3

import (
	"fmt"
	"testing"

	"github.com/czcorpus/klogproc-core/logbuffer"
	mapka3Core "github.com/czcorpus/klogproc-core/storage/mapka3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsPageLoadOnly(t *testing.T) {
	assert.True(t, isPageLoadOnly(map[string]int{"Marker": 3, "Polygon": 1}))
	assert.False(t, isPageLoadOnly(map[string]int{"Marker": 3}))
	assert.False(t, isPageLoadOnly(map[string]int{"Marker": 4, "Polygon": 1}))
	assert.False(t, isPageLoadOnly(map[string]int{"Marker": 3, "Polygon": 1, "Point": 1}))
	assert.False(t, isPageLoadOnly(map[string]int{"Point": 4}))
}

func mkLine(message, datetime string) string {
	return fmt.Sprintf(
		`{"message":"%s","context":{},"level":200,"level_name":"INFO","channel":"access",`+
			`"datetime":"%s","extra":{"session_selector":"abc","user_id":"1234",`+
			`"url":"/mapka/x","ip":"127.0.0.1","http_method":"POST","server":"korpus.cz",`+
			`"forwarded_for":"10.0.0.1"}}`,
		message, datetime,
	)
}

// storedQueries processes lines the way klogproc does and returns
// final stored query documents (ID => cluster size)
func storedQueries(t *testing.T, lines []string) map[string]int {
	tr := NewTransformer(
		&logbuffer.BufferConf{
			HistoryLookupItems:   20,
			AnalysisIntervalSecs: 120,
			ClusteringDBScan:     &logbuffer.ClusteringDBScanConf{MinDensity: 3, Epsilon: 30},
		},
		[]int{},
	)
	lp := &LineParser{}
	docs := make(map[string]*mapka3Core.OutputRecord)
	for i, line := range lines {
		rec, err := lp.ParseLine(line, int64(i))
		require.NoError(t, err)
		prep, err := tr.Preprocess(rec, nil)
		require.NoError(t, err)
		for _, p := range prep {
			out, err := tr.Transform(p)
			require.NoError(t, err)
			tOut := out.(*mapka3Core.OutputRecord)
			docs[tOut.ID] = tOut
		}
	}
	ans := make(map[string]int)
	for id, d := range docs {
		if d.IsQuery {
			ans[id] = d.ClusterSize
		}
	}
	return ans
}

func TestPageLoadIsNotQuery(t *testing.T) {
	ans := storedQueries(t, []string{
		mkLine("Marker", "2023-10-19T14:19:17.010000+02:00"),
		mkLine("Marker", "2023-10-19T14:19:17.020000+02:00"),
		mkLine("Marker", "2023-10-19T14:19:17.030000+02:00"),
		mkLine("Polygon", "2023-10-19T14:19:17.040000+02:00"),
	})
	assert.Empty(t, ans)
}

func TestPageLoadWithInteractionIsQuery(t *testing.T) {
	ans := storedQueries(t, []string{
		mkLine("Marker", "2023-10-19T14:19:17.010000+02:00"),
		mkLine("Marker", "2023-10-19T14:19:17.020000+02:00"),
		mkLine("Marker", "2023-10-19T14:19:17.030000+02:00"),
		mkLine("Polygon", "2023-10-19T14:19:17.040000+02:00"),
		mkLine("Point", "2023-10-19T14:19:30.000000+02:00"),
		mkLine("SelectObce", "2023-10-19T14:19:45.000000+02:00"),
	})
	require.Len(t, ans, 1)
	for _, size := range ans {
		assert.Equal(t, 6, size)
	}
}
