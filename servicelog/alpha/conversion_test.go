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

package alpha

import (
	"testing"
	"time"

	"github.com/czcorpus/klogproc-core/storage"
	alphaCore "github.com/czcorpus/klogproc-core/storage/alpha"
	"github.com/stretchr/testify/assert"
)

const (
	indexLine = `{"time": "2026-12-15T15:58:28.235+00:00", "action": "index", "ip": "176.114.251.26", ` +
		`"remote_addr": "127.0.0.1", "user_agent": "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 ` +
		`(KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36", "referer": "", "user_id": "1531"}`

	searchLine = `{"time": "2026-12-15T15:58:47.817+00:00", "action": "corpus-search", "ip": "176.114.251.26", ` +
		`"remote_addr": "127.0.0.1", "user_agent": "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 ` +
		`(KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36", "referer": "https://alpha.korpus.cz/", ` +
		`"corpname": "ortofon_v3", "query": "[lemma=\"stát\" & tag=\"V.*\"][lc=\"za\"][tag=\"N...4.*\"]"}`
)

func transformLine(t *testing.T, line string) *alphaCore.OutputRecord {
	return transformLineWithAnon(t, line, []int{})
}

func transformLineWithAnon(t *testing.T, line string, anonymousUsers []int) *alphaCore.OutputRecord {
	p := NewLineParser(nil)
	in, err := p.ParseLine(line, 1)
	assert.NoError(t, err)
	assert.True(t, in.IsProcessable())
	tr := NewTransformer(anonymousUsers)
	out, err := tr.Transform(in)
	assert.NoError(t, err)
	return out.(*alphaCore.OutputRecord)
}

func TestTransformIndex(t *testing.T) {
	out := transformLine(t, indexLine)
	assert.Equal(t, storage.AppTypeAlpha, out.Type)
	assert.Equal(t, "index", out.Action)
	assert.False(t, out.IsQuery)
	assert.Equal(t, "1531", out.UserID)
	assert.False(t, out.IsAnonymous)
	assert.Equal(t, "176.114.251.26", out.IPAddress)
	assert.Equal(t, "", out.CorpusID)
	assert.Equal(t, "", out.Query)
	assert.Equal(t, "2026-12-15T15:58:28Z", out.Datetime)
	assert.Equal(
		t,
		time.Date(2026, 12, 15, 15, 58, 28, 235000000, time.UTC),
		out.GetTime().UTC(),
	)
	assert.NotEmpty(t, out.ID)
}

func TestTransformCorpusSearch(t *testing.T) {
	out := transformLine(t, searchLine)
	assert.Equal(t, "corpus-search", out.Action)
	assert.True(t, out.IsQuery)
	assert.Equal(t, "ortofon_v3", out.CorpusID)
	assert.Equal(t, `[lemma="stát" & tag="V.*"][lc="za"][tag="N...4.*"]`, out.Query)
	assert.Equal(t, "https://alpha.korpus.cz/", out.Referer)
	assert.Equal(t, "", out.UserID)
	assert.True(t, out.IsAnonymous)
	assert.Equal(t, "2026-12-15T15:58:47Z", out.Datetime)
}

func TestDeterministicID(t *testing.T) {
	a := transformLine(t, searchLine)
	b := transformLine(t, searchLine)
	c := transformLine(t, indexLine)
	assert.Equal(t, a.ID, b.ID)
	assert.NotEqual(t, a.ID, c.ID)
}

func TestNotProcessableWithoutAction(t *testing.T) {
	p := NewLineParser(nil)
	in, err := p.ParseLine(`{"time": "2026-12-15T15:58:28.235+00:00", "ip": "1.2.3.4"}`, 1)
	assert.NoError(t, err)
	assert.False(t, in.IsProcessable())
}

func TestAnonymousUserFromList(t *testing.T) {
	out := transformLineWithAnon(t, indexLine, []int{4230, 1531})
	assert.Equal(t, "1531", out.UserID)
	assert.True(t, out.IsAnonymous)
}
