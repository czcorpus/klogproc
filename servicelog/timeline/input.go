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

// Package timeline handles logging of the Timeline application.
// Timeline (a Shiny/R app) does not produce any usable log itself,
// so its usage is reconstructed from the MQuery log - each user action
// in Timeline produces a burst of MQuery requests which we group
// into a single "action" record (see grouping.go).
package timeline

import (
	"net"
	"strings"
	"time"

	"github.com/czcorpus/klogproc-core/storage"
)

// timelineUserAgents lists user agent substrings identifying
// requests sent by Timeline (R's httr/curl client).
var timelineUserAgents = []string{"r-curl"}

// InputRecord represents a MQuery log record (gokit logging middleware
// format) along with information about the Timeline action group
// the record belongs to (filled in during the "preprocess" phase).
type InputRecord struct {
	Level          string  `json:"level"`
	Time           string  `json:"time"`
	Latency        float64 `json:"latency"`
	ClientIP       string  `json:"clientIP"`
	Method         string  `json:"method"`
	Status         int     `json:"status"`
	ErrorMessage   string  `json:"errorMessage"`
	BodySize       int     `json:"bodySize"`
	Path           string  `json:"path"`
	UserAgentValue string  `json:"userAgent"`
	CorpusId       string  `json:"corpusId"`

	// group is a snapshot of the action group state right after
	// this record was added to it
	group *groupSnapshot
}

// GetTime returns the time the request was finished
// (this is how the gokit logging middleware works)
func (r *InputRecord) GetTime() time.Time {
	if r.Time == "" {
		return time.Time{}
	}
	if r.Time[len(r.Time)-1] == 'Z' {
		return storage.ConvertDatetimeString(r.Time[:len(r.Time)-1] + "+00:00")
	}
	return storage.ConvertDatetimeString(r.Time)
}

// GetStartTime returns an estimated time the request was started
func (r *InputRecord) GetStartTime() time.Time {
	return r.GetTime().Add(-time.Duration(r.Latency * float64(time.Second)))
}

func (r *InputRecord) GetClientIP() net.IP {
	return net.ParseIP(r.ClientIP)
}

func (r *InputRecord) ClusteringClientID() string {
	return storage.GenerateRandomClusteringID()
}

func (r *InputRecord) ClusterSize() int {
	return 0
}

func (r *InputRecord) SetCluster(size int) {
}

func (r *InputRecord) GetUserAgent() string {
	return r.UserAgentValue
}

// IsTimelineClient tests whether the request was sent by Timeline
func (r *InputRecord) IsTimelineClient() bool {
	for _, ua := range timelineUserAgents {
		if strings.Contains(r.UserAgentValue, ua) {
			return true
		}
	}
	return false
}

// IsProcessable returns true only for Timeline-originated HTTP requests
// to MQuery endpoints Timeline actually uses. Everything else in the
// MQuery log is ignored.
func (r *InputRecord) IsProcessable() bool {
	if r.Method == "" || !r.IsTimelineClient() {
		return false
	}
	_, ok := parseRequest(r.Path)
	return ok
}

func (r *InputRecord) IsSuspicious() bool {
	return false
}

func (r *InputRecord) ExportError() *storage.ErrorRecord {
	if r.ErrorMessage != "" {
		return &storage.ErrorRecord{
			Name: r.ErrorMessage,
		}
	}
	return nil
}
