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
	"net"
	"time"

	"github.com/czcorpus/cnc-gokit/unireq"
	"github.com/czcorpus/klogproc-core/storage"
)

const (
	ActionIndex        = "index"
	ActionCorpusSearch = "corpus-search"
)

// InputRecord represents a raw-parsed version of Alpha's interaction log
type InputRecord struct {
	Time string `json:"time"`
	// Action is either "index" or "corpus-search"
	Action string `json:"action"`
	// IP is the actual client IP
	IP string `json:"ip"`
	// RemoteAddr is typically a proxy address
	RemoteAddr     string `json:"remote_addr"`
	UserAgentValue string `json:"user_agent"`
	Referer        string `json:"referer"`
	UserID         string `json:"user_id"`
	Corpname       string `json:"corpname"`
	Query          string `json:"query"`
}

// GetTime returns a normalized log date and time information
func (r *InputRecord) GetTime() time.Time {
	if r.Time == "" {
		return time.Time{}
	}
	if r.Time[len(r.Time)-1] == 'Z' {
		return storage.ConvertDatetimeString(r.Time[:len(r.Time)-1] + "+00:00")
	}
	return storage.ConvertDatetimeString(r.Time)
}

func (r *InputRecord) GetClientIP() net.IP {
	return net.ParseIP(r.IP)
}

func (rec *InputRecord) ClusteringClientID() string {
	return storage.GenerateRandomClusteringID()
}

func (rec *InputRecord) ClusterSize() int {
	return 0
}

func (rec *InputRecord) SetCluster(size int) {
}

func (r *InputRecord) GetUserAgent() string {
	return r.UserAgentValue
}

// note: this is to comply with other interface
func (r *InputRecord) UserAgent() string {
	return r.UserAgentValue
}

func (r *InputRecord) IsProcessable() bool {
	return r.Action != ""
}

func (rec *InputRecord) IsSuspicious() bool {
	return false
}

func (rec *InputRecord) IsAI() bool {
	return unireq.IsAIBot(rec)
}

func (rec *InputRecord) IsQuery() bool {
	return rec.Action == ActionCorpusSearch
}
