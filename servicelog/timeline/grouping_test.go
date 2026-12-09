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
	"bufio"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/czcorpus/klogproc-core/storage"
	timelineCore "github.com/czcorpus/klogproc-core/storage/timeline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rCurlUA = "libcurl/8.14.1 r-curl/8.2.0 httr/1.4.9"

// process runs records through Preprocess + Transform the way klogproc
// does it and returns the final (last written) action for each ID,
// in the order the actions were first seen.
func process(t *testing.T, tr *Transformer, recs []*InputRecord) []*timelineCore.OutputRecord {
	byID := make(map[string]*timelineCore.OutputRecord)
	order := []string{}
	for _, rec := range recs {
		if !rec.IsProcessable() {
			continue
		}
		prep, err := tr.Preprocess(rec, nil)
		require.NoError(t, err)
		for _, p := range prep {
			out, err := tr.Transform(p)
			require.NoError(t, err)
			tOut := out.(*timelineCore.OutputRecord)
			if _, ok := byID[tOut.ID]; !ok {
				order = append(order, tOut.ID)
			}
			byID[tOut.ID] = tOut
		}
	}
	ans := make([]*timelineCore.OutputRecord, len(order))
	for i, id := range order {
		ans[i] = byID[id]
	}
	return ans
}

func loadSample(t *testing.T) []*InputRecord {
	f, err := os.Open("testdata/sample.jsonl")
	require.NoError(t, err)
	defer f.Close()
	lp := &LineParser{}
	ans := []*InputRecord{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	var i int64
	for sc.Scan() {
		rec, err := lp.ParseLine(sc.Text(), i)
		require.NoError(t, err)
		ans = append(ans, rec)
		i++
	}
	return ans
}

func ttRec(lemma, corp, tm string, latency float64) *InputRecord {
	q := url.QueryEscape(fmt.Sprintf(`[lemma="%s"]`, lemma))
	return &InputRecord{
		Method:         "GET",
		ClientIP:       "192.168.1.33",
		UserAgentValue: rCurlUA,
		Latency:        latency,
		Path:           fmt.Sprintf("/text-types/%s?q=%s&attr=doc.date", corp, q),
		CorpusId:       corp,
		Time:           tm,
	}
}

func collRec(lemma, from, to, tm string) *InputRecord {
	q := url.QueryEscape(fmt.Sprintf(`[lemma="%s"] within <doc date>="%s" & date!>="%s" />`, lemma, from, to))
	return &InputRecord{
		Method:         "GET",
		ClientIP:       "192.168.1.33",
		UserAgentValue: rCurlUA,
		Latency:        0.03,
		Path:           fmt.Sprintf("/collocations/online_2?q=%s&srchAttr=lemma&measure=logDice", q),
		CorpusId:       "online_2",
		Time:           tm,
	}
}

func TestSampleLog(t *testing.T) {
	actions := process(t, NewTransformer(DefaultMaxGap), loadSample(t))
	require.Len(t, actions, 4)

	expected := []struct {
		action      string
		numReqs     int
		numQueries  int
		numCorpora  int
		datetime    string
		queryPrefix string
	}{
		{ActionSimple, 3, 1, 3, "2026-12-09T09:36:22+01:00", `[lemma="cesta"]`},
		{ActionCompareCompanions, 6, 2, 3, "2026-12-09T09:44:38+01:00", `[lemma="nový"]`},
		{ActionCompareCompanions, 6, 2, 3, "2026-12-09T09:45:44+01:00", `[lemma="dobrý"]`},
		{ActionDiaColl, 6, 1, 1, "2026-12-09T09:46:07+01:00", `[lemma="časopis"]`},
	}
	for i, exp := range expected {
		act := actions[i]
		assert.Equal(t, storage.AppTypeTimeline, act.Type)
		assert.Equal(t, exp.action, act.Action, "action %d", i)
		assert.Equal(t, exp.numReqs, act.NumRequests, "action %d", i)
		assert.Equal(t, exp.numQueries, act.NumDistinctQueries, "action %d", i)
		assert.Len(t, act.Corpora, exp.numCorpora, "action %d", i)
		assert.Equal(t, exp.datetime, act.Datetime, "action %d", i)
		assert.Contains(t, act.Query, exp.queryPrefix, "action %d", i)
		assert.True(t, act.IsQuery)
		assert.Equal(t, act.ID, act.GenerateDeterministicID())
	}
	assert.Contains(t, actions[3].Query, `date>="*"`)
}

func TestIDsAreStableAcrossRuns(t *testing.T) {
	a1 := process(t, NewTransformer(DefaultMaxGap), loadSample(t))
	a2 := process(t, NewTransformer(DefaultMaxGap), loadSample(t))
	require.Equal(t, len(a1), len(a2))
	for i := range a1 {
		assert.Equal(t, a1[i].ID, a2[i].ID)
	}
}

func TestSlowRequestsStayInGroup(t *testing.T) {
	// each request takes 20s but Timeline sends them one after another,
	// so they belong to a single action
	recs := []*InputRecord{
		ttRec("pes", "online_1", "2026-12-09T10:00:20+01:00", 20),
		ttRec("pes", "online_2_archive", "2026-12-09T10:00:40+01:00", 19.8),
		ttRec("pes", "online_2", "2026-12-09T10:01:00+01:00", 19.9),
	}
	actions := process(t, NewTransformer(DefaultMaxGap), recs)
	require.Len(t, actions, 1)
	assert.Equal(t, ActionSimple, actions[0].Action)
	assert.Equal(t, 3, actions[0].NumRequests)
}

func TestGapSplitsActions(t *testing.T) {
	recs := []*InputRecord{
		ttRec("pes", "online_1", "2026-12-09T10:00:00+01:00", 0.5),
		ttRec("pes", "online_2", "2026-12-09T10:00:01+01:00", 0.5),
		ttRec("kočka", "online_1", "2026-12-09T10:00:10+01:00", 0.5),
		ttRec("kočka", "online_2", "2026-12-09T10:00:11+01:00", 0.5),
	}
	actions := process(t, NewTransformer(DefaultMaxGap), recs)
	require.Len(t, actions, 2)
	assert.Equal(t, ActionSimple, actions[0].Action)
	assert.Equal(t, ActionSimple, actions[1].Action)
}

func TestInterleavedDiaCollAndSimple(t *testing.T) {
	recs := []*InputRecord{
		ttRec("pes", "online_1", "2026-12-09T10:00:00+01:00", 0.5),
		collRec("kočka", "2026-01-01", "2026-02-01", "2026-12-09T10:00:00+01:00"),
		ttRec("pes", "online_2_archive", "2026-12-09T10:00:01+01:00", 0.9),
		collRec("kočka", "2026-02-01", "2026-03-01", "2026-12-09T10:00:01+01:00"),
		collRec("kočka", "2026-03-01", "2026-04-01", "2026-12-09T10:00:01+01:00"),
		ttRec("pes", "online_2", "2026-12-09T10:00:02+01:00", 0.2),
	}
	actions := process(t, NewTransformer(DefaultMaxGap), recs)
	require.Len(t, actions, 2)
	assert.Equal(t, ActionSimple, actions[0].Action)
	assert.Equal(t, 3, actions[0].NumRequests)
	assert.Equal(t, ActionDiaColl, actions[1].Action)
	assert.Equal(t, 3, actions[1].NumRequests)
	assert.Equal(t, 1, actions[1].NumDistinctQueries)
}

func TestIsProcessable(t *testing.T) {
	rec := ttRec("pes", "online_1", "2026-12-09T10:00:00+01:00", 0.5)
	assert.True(t, rec.IsProcessable())

	other := *rec
	other.UserAgentValue = "Mozilla/5.0"
	assert.False(t, other.IsProcessable())

	other = *rec
	other.Path = "/concordance/online_1?q=foo"
	assert.False(t, other.IsProcessable())

	other = *rec
	other.Method = ""
	assert.False(t, other.IsProcessable())
}

func TestParseRequestCollocationsNormalization(t *testing.T) {
	s1, ok := parseRequest(collRec("pes", "2026-01-01", "2026-02-01", "2026-12-09T10:00:00+01:00").Path)
	require.True(t, ok)
	s2, ok := parseRequest(collRec("pes", "2026-05-01", "2026-06-01", "2026-12-09T10:00:00+01:00").Path)
	require.True(t, ok)
	s3, ok := parseRequest(collRec("kočka", "2026-05-01", "2026-06-01", "2026-12-09T10:00:00+01:00").Path)
	require.True(t, ok)
	assert.Equal(t, streamCollocations, s1.stream)
	assert.Equal(t, s1.key, s2.key)
	assert.NotEqual(t, s1.key, s3.key)
}

func TestParseRequestCollocationsPubyearWindows(t *testing.T) {
	mk := func(from, to string) string {
		return "/collocations/hickok_monitor_core_0?q=" + url.QueryEscape(
			fmt.Sprintf(`[lemma="národ"] within <text pubyear>="%s" & pubyear!>="%s" />`, from, to)) +
			"&srchAttr=lemma&measure=logDice"
	}
	s1, ok := parseRequest(mk("1800", "1850"))
	require.True(t, ok)
	s2, ok := parseRequest(mk("1950", "2000"))
	require.True(t, ok)
	assert.Equal(t, s1.key, s2.key)
	assert.Contains(t, s1.query, `pubyear>="*"`)
}
