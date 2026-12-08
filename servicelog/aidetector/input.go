// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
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

package aidetector

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/czcorpus/klogproc-core/storage"
)

const (
	queryMethod = "POST"
	queryPath   = "/classify"
)

// InputRecord represents a raw-parsed version of AI-Detector access log
// Example:
// {"timestamp":"2026-12-08T10:27:28","level":"INFO","remote_addr":"...",
// "method":"POST","path":"/classify","status":200,"duration_s":10.126,"user_agent":"..."}
type InputRecord struct {
	Timestamp  string  `json:"timestamp"`
	Level      string  `json:"level"`
	RemoteAddr string  `json:"remote_addr"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Status     int     `json:"status"`
	DurationS  float64 `json:"duration_s"`
	UserAgent  string  `json:"user_agent"`
}

// GetTime returns a normalized log date and time information.
// The timestamp is expected without timezone info (e.g. 2026-12-08T10:27:28),
// but a fractional part, a trailing 'Z' or an explicit offset are tolerated.
func (r *InputRecord) GetTime() time.Time {
	ts := r.Timestamp
	if ts == "" {
		return time.Time{}
	}
	if ts[len(ts)-1] == 'Z' {
		ts = ts[:len(ts)-1] + "+00:00"
	}
	var tz string
	if len(ts) > 19 && (ts[len(ts)-6] == '+' || ts[len(ts)-6] == '-') {
		tz = ts[len(ts)-6:]
		ts = ts[:len(ts)-6]
	}
	if i := strings.IndexByte(ts, '.'); i >= 0 {
		ts = ts[:i] // seconds precision is sufficient
	}
	if tz != "" {
		return storage.ConvertDatetimeString(ts + tz)
	}
	return storage.ConvertDatetimeStringNoTZ(ts)
}

func (r *InputRecord) GetClientIP() net.IP {
	return net.ParseIP(r.RemoteAddr)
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
	return r.UserAgent
}

func (r *InputRecord) IsProcessable() bool {
	// process only http requests
	return r.Method != ""
}

func (r *InputRecord) IsSuspicious() bool {
	return false
}

// IsQuery returns true for text classification requests
func (r *InputRecord) IsQuery() bool {
	return strings.ToUpper(r.Method) == queryMethod && strings.TrimRight(r.Path, "/") == queryPath
}

// ExportError creates an error record for failed (4xx, 5xx) requests
func (r *InputRecord) ExportError() *storage.ErrorRecord {
	if r.Status >= 400 {
		return &storage.ErrorRecord{
			Name: fmt.Sprintf("HTTP %d", r.Status),
		}
	}
	return nil
}
