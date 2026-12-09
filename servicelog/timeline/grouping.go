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

// How Timeline actions are reconstructed
// ---------------------------------------
//
// Timeline has four functions: Simple, Compare, Companions and DiaColl.
// Each user action produces a burst of MQuery requests:
//
//   - Simple: /text-types/{corp} for 3 corpora, all with the same query
//   - Compare, Companions: the same as Simple, but for 2+ different queries
//     (the two functions cannot be told apart from requests, so we report
//     them as "compare-companions")
//   - DiaColl: /collocations/{corp} for N sliding date windows of
//     the same query
//
// All the requests come from the Shiny server (i.e. the same IP and UA
// for all the users), so we cannot identify individual users. Instead,
// requests are split into independent "streams" (client IP + endpoint type)
// and within a stream, a request belongs to the currently open group
// if it started no later than `maxGap` after the previous request in
// the group had finished. Timeline's requests are sequential, so within
// an action the gap is close to zero no matter how slow MQuery is.
//
// Each request yields an action record with an ID derived from the group's
// first request. The storage (ElasticSearch) overwrites documents with
// the same ID, so the last write (the complete group) wins. This means we
// don't have to wait for a group to "close" (klogproc has no end-of-input
// hook) and nothing is lost at the end of a batch run.
//
// Known limitations:
//   - two users running Simple within a few seconds of each other are
//     reported as one "compare-companions" action
//   - if a batch run stops in the middle of a group, the rest of the group
//     is reported as a separate action by the next run

import (
	"crypto/sha1"
	"encoding/hex"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMaxGap is the default maximum time between the end of a request
	// and the start of the next request for them to be considered part of
	// the same user action.
	DefaultMaxGap = 3 * time.Second

	ActionSimple            = "simple"
	ActionCompareCompanions = "compare-companions"
	ActionDiaColl           = "diacoll"

	streamTextTypes    = "text-types"
	streamCollocations = "collocations"
)

// dateCondRegexp matches range conditions DiaColl uses to define
// sliding windows (e.g. `date>="2026-06-08"`, `date!>="2026-07-08"`,
// `pubyear>="1800"`, `year!>="1850"`)
var dateCondRegexp = regexp.MustCompile(`([\w.]+\s*!?>=)\s*"[^"]*"`)

// requestSignature describes a request in a way that requests
// belonging to the same Timeline query are equal.
type requestSignature struct {
	stream string
	key    string
	query  string
	corpus string
}

// parseRequest parses a MQuery request path (incl. query string)
// and creates a signature. For unsupported endpoints, false is returned.
func parseRequest(path string) (requestSignature, bool) {
	u, err := url.Parse(path)
	if err != nil {
		return requestSignature{}, false
	}
	elms := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(elms) != 2 || elms[1] == "" {
		return requestSignature{}, false
	}
	args := u.Query()
	q := args.Get("q")
	switch elms[0] {
	case streamTextTypes:
		// note: corpus is intentionally not a part of the key
		// as a single query is sent to multiple corpora
		return requestSignature{
			stream: streamTextTypes,
			key:    strings.Join([]string{q, args.Get("attr")}, "|"),
			query:  q,
			corpus: elms[1],
		}, true
	case streamCollocations:
		normQ := dateCondRegexp.ReplaceAllString(q, `$1"*"`)
		return requestSignature{
			stream: streamCollocations,
			key: strings.Join(
				[]string{
					normQ, args.Get("srchAttr"), args.Get("measure"),
					args.Get("srchLeft"), args.Get("srchRight"),
				},
				"|",
			),
			query:  normQ,
			corpus: elms[1],
		}, true
	}
	return requestSignature{}, false
}

// groupSnapshot is an immutable copy of a group state
// attached to individual input records.
type groupSnapshot struct {
	ID                 string
	Datetime           time.Time
	Action             string
	NumRequests        int
	NumDistinctQueries int
	Corpora            []string
	ProcTime           float64
	Query              string
	ErrorMessage       string
}

type actionGroup struct {
	id           string
	stream       string
	datetime     time.Time
	start        time.Time
	lastEnd      time.Time
	signatures   map[string]struct{}
	corpora      []string
	numRequests  int
	procTime     float64
	firstQuery   string
	errorMessage string
}

func (g *actionGroup) action() string {
	if g.stream == streamCollocations {
		return ActionDiaColl
	}
	if len(g.signatures) > 1 {
		return ActionCompareCompanions
	}
	return ActionSimple
}

func (g *actionGroup) add(rec *InputRecord, sig requestSignature) {
	g.signatures[sig.key] = struct{}{}
	if !slices.Contains(g.corpora, sig.corpus) {
		g.corpora = append(g.corpora, sig.corpus)
	}
	g.numRequests++
	g.procTime += rec.Latency
	if end := rec.GetTime(); end.After(g.lastEnd) {
		g.lastEnd = end
	}
	if g.errorMessage == "" && rec.ErrorMessage != "" {
		g.errorMessage = rec.ErrorMessage
	}
}

func (g *actionGroup) snapshot() *groupSnapshot {
	return &groupSnapshot{
		ID:                 g.id,
		Datetime:           g.datetime,
		Action:             g.action(),
		NumRequests:        g.numRequests,
		NumDistinctQueries: len(g.signatures),
		Corpora:            slices.Clone(g.corpora),
		ProcTime:           g.procTime,
		Query:              g.firstQuery,
		ErrorMessage:       g.errorMessage,
	}
}

// accepts tests whether a request (by its start and end time)
// belongs to the group
func (g *actionGroup) accepts(reqStart, reqEnd time.Time, maxGap time.Duration) bool {
	return !reqStart.After(g.lastEnd.Add(maxGap)) && !reqEnd.Before(g.start.Add(-maxGap))
}

func newActionGroup(rec *InputRecord, sig requestSignature) *actionGroup {
	idSrc := strings.Join(
		[]string{sig.stream, rec.ClientIP, rec.UserAgentValue, rec.Time, rec.Path}, "\n")
	sum := sha1.Sum([]byte(idSrc))
	return &actionGroup{
		id:         hex.EncodeToString(sum[:]),
		stream:     sig.stream,
		datetime:   rec.GetTime(),
		start:      rec.GetStartTime(),
		lastEnd:    rec.GetTime(),
		signatures: make(map[string]struct{}),
		firstQuery: sig.query,
	}
}

// grouper keeps currently open action groups (one per stream)
type grouper struct {
	mu     sync.Mutex
	maxGap time.Duration
	open   map[string]*actionGroup
}

// add adds a record to a matching open group (or to a new one)
// and attaches the resulting group snapshot to the record.
// The record must be processable (see InputRecord.IsProcessable).
func (gr *grouper) add(rec *InputRecord) bool {
	sig, ok := parseRequest(rec.Path)
	if !ok {
		return false
	}
	gr.mu.Lock()
	defer gr.mu.Unlock()
	streamKey := rec.ClientIP + "|" + rec.UserAgentValue + "|" + sig.stream
	curr := gr.open[streamKey]
	if curr == nil || !curr.accepts(rec.GetStartTime(), rec.GetTime(), gr.maxGap) {
		curr = newActionGroup(rec, sig)
		gr.open[streamKey] = curr
	}
	curr.add(rec, sig)
	rec.group = curr.snapshot()
	return true
}

func newGrouper(maxGap time.Duration) *grouper {
	return &grouper{
		maxGap: maxGap,
		open:   make(map[string]*actionGroup),
	}
}
