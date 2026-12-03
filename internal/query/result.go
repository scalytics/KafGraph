// Copyright 2026 Scalytics, Inc.
// Copyright 2026 Mirko Kämpf
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package query

// ResultSet holds the output of a query execution.
type ResultSet struct {
	Columns []string
	Rows    []Row
	// Stats counts what the statement changed in the graph. It is nil when
	// nothing changed. The Bolt server sends it as the "stats" of the PULL
	// summary.
	Stats Stats
}

// Update counter keys, named as in the Bolt PULL summary.
const (
	StatNodesCreated         = "nodes-created"
	StatNodesDeleted         = "nodes-deleted"
	StatRelationshipsCreated = "relationships-created"
	StatRelationshipsDeleted = "relationships-deleted"
	StatPropertiesSet        = "properties-set"
	StatLabelsAdded          = "labels-added"
)

// Stats counts graph updates by key (StatNodesCreated, ...).
type Stats map[string]int64

// Add increases the counter key by n. It ignores n <= 0, so a statement that
// changed nothing keeps nil Stats.
func (s *Stats) Add(key string, n int64) {
	if n <= 0 {
		return
	}
	if *s == nil {
		*s = Stats{}
	}
	(*s)[key] += n
}

// Merge adds all counters of o to s.
func (s *Stats) Merge(o Stats) {
	for k, n := range o {
		s.Add(k, n)
	}
}

// Row is a single result row keyed by column name.
type Row map[string]any
