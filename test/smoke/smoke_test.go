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

package smoke

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// One test per case of PLAN.md; the comment quotes its assertion.

// COMP-kafgraph-01: GET /health → 200, {"status":"ok"}.
func TestCOMP_kafgraph_01(t *testing.T) {
	smokeCase(t, 1)
	r := call(t, http.MethodGet, "/health", nil)
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	var body map[string]any
	require.NoError(t, json.Unmarshal(r.body, &body), string(r.body))
	assert.Equal(t, "ok", body["status"])
}

// COMP-kafgraph-02: GET /ready → 200, reports Kafka consumer lag.
func TestCOMP_kafgraph_02(t *testing.T) {
	smokeCase(t, 2)
	r := call(t, http.MethodGet, "/ready", nil)
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	var body any
	require.NoError(t, json.Unmarshal(r.body, &body), string(r.body))
	assert.True(t, hasLag(body), "no consumer lag in %s", r.body)
}

// COMP-kafgraph-03: driver connect bolt://… → session established within 5s.
func TestCOMP_kafgraph_03(t *testing.T) {
	smokeCase(t, 3)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, newDriver(t).VerifyConnectivity(ctx))
}

// COMP-kafgraph-04: CALL dbms.components() → contains component KafGraph, semver.
func TestCOMP_kafgraph_04(t *testing.T) {
	smokeCase(t, 4)
	r := mustCypher(t, "CALL dbms.components()")
	semver := regexp.MustCompile(`^v?\d+\.\d+\.\d+`)
	found := false
	for _, rec := range r.records {
		vals := flatten(rec.Values)
		if contains(vals, func(s string) bool { return s == "KafGraph" }) &&
			contains(vals, semver.MatchString) {
			found = true
		}
	}
	assert.True(t, found, "no record with KafGraph and a semver: %v", recordValues(r.records))
}

// decisionCreated is set by case 05; case 06 reads the node 05 wrote.
var decisionCreated bool

func createDecision(t *testing.T) cypherResult {
	t.Helper()
	created, decisionCreated = true, true // before the query: a write may land even if the reply fails
	return mustCypher(t, fmt.Sprintf("CREATE (:Decision {trace_id:'%s', immutable:true})", runID))
}

// COMP-kafgraph-05: CREATE (:Decision {trace_id:'smoke-<ts>', immutable:true}) → 1 node created.
func TestCOMP_kafgraph_05(t *testing.T) {
	smokeCase(t, 5)
	r := createDecision(t)
	assert.Equal(t, 1, r.summary.Counters().NodesCreated(), "nodes created")
}

// COMP-kafgraph-06: MATCH (d:Decision {trace_id:'smoke-<ts>'}) RETURN d → 1 row, immutable=true.
func TestCOMP_kafgraph_06(t *testing.T) {
	smokeCase(t, 6)
	if !decisionCreated {
		createDecision(t)
	}
	r := mustCypher(t, fmt.Sprintf("MATCH (d:Decision {trace_id:'%s'}) RETURN d", runID))
	require.Len(t, r.records, 1)
	v, ok := r.records[0].Get("d")
	require.True(t, ok, "column d")
	node, ok := v.(neo4j.Node)
	require.True(t, ok, "d is %T, not a node", v)
	assert.Equal(t, true, node.Props["immutable"])
}

// COMP-kafgraph-07: produce to ops.agent.decisions, query after 10s → node with matching trace_id.
func TestCOMP_kafgraph_07(t *testing.T) {
	smokeCase(t, 7)
	if tgt.kafka == "" {
		t.Fatal("needs a Kafka broker in KAFGRAPH_SMOKE_KAFKA_BROKERS")
	}
	// KG-11 defines the record format of ops.agent.decisions and adds the
	// producer here.
	t.Fatal("not implemented: KG-11")
}

// COMP-kafgraph-08: GET /api/v1/reflections → 200, array with cycle types daily/weekly/monthly.
func TestCOMP_kafgraph_08(t *testing.T) {
	smokeCase(t, 8)
	r := call(t, http.MethodGet, "/api/v1/reflections", nil)
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	var arr []any
	require.NoError(t, json.Unmarshal(r.body, &arr), "not a JSON array: %s", r.body)
	vals := flatten(arr)
	for _, cycle := range []string{"daily", "weekly", "monthly"} {
		assert.True(t, contains(vals, func(s string) bool { return s == cycle }), "no cycle %q in %s", cycle, r.body)
	}
}

// jobID is set by case 09; case 10 reads that job.
var jobID string

func runReflection(t *testing.T) {
	t.Helper()
	r := call(t, http.MethodPost, "/api/v1/reflections/run", map[string]string{"cycle": "daily"})
	require.Equal(t, http.StatusAccepted, r.status, string(r.body))
	var body map[string]any
	require.NoError(t, json.Unmarshal(r.body, &body), string(r.body))
	id, _ := body["job_id"].(string)
	require.NotEmpty(t, id, "job_id in %s", r.body)
	jobID = id
}

// COMP-kafgraph-09: POST /api/v1/reflections/run {"cycle":"daily"} → 202, returns job_id.
func TestCOMP_kafgraph_09(t *testing.T) {
	smokeCase(t, 9)
	runReflection(t)
}

// COMP-kafgraph-10: GET /api/v1/reflections/jobs/<id> → 200, terminal status within 60s.
func TestCOMP_kafgraph_10(t *testing.T) {
	smokeCase(t, 10)
	if jobID == "" {
		runReflection(t)
	}
	terminal := map[string]bool{
		"completed": true, "succeeded": true, "success": true, "done": true,
		"failed": true, "error": true, "cancelled": true, "canceled": true,
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		r := call(t, http.MethodGet, "/api/v1/reflections/jobs/"+jobID, nil)
		require.Equal(t, http.StatusOK, r.status, string(r.body))
		var body map[string]any
		require.NoError(t, json.Unmarshal(r.body, &body), string(r.body))
		status, _ := body["status"].(string)
		if terminal[strings.ToLower(status)] {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s not terminal after 60s: %s", jobID, r.body)
		}
		time.Sleep(time.Second)
	}
}

// COMP-kafgraph-11: MATCH (s:Schema)-[:EVOLVED_FROM]->(p:Schema) RETURN count(*) → >= 0, no error.
func TestCOMP_kafgraph_11(t *testing.T) {
	smokeCase(t, 11)
	r := mustCypher(t, "MATCH (s:Schema)-[:EVOLVED_FROM]->(p:Schema) RETURN count(*)")
	require.Len(t, r.records, 1)
	require.Len(t, r.records[0].Values, 1)
	n, ok := r.records[0].Values[0].(int64)
	require.True(t, ok, "count(*) is %T", r.records[0].Values[0])
	assert.GreaterOrEqual(t, n, int64(0))
}

// COMP-kafgraph-12: DELETE /api/v1/entities/<id> → 204, follow-up query returns 0 rows.
func TestCOMP_kafgraph_12(t *testing.T) {
	smokeCase(t, 12)
	// Setup over KafGraph's node API: one node carrying the run's trace_id.
	created = true
	c := call(t, http.MethodPost, "/api/v1/nodes", map[string]any{
		"label":      "SmokeErasure",
		"properties": map[string]any{"trace_id": runID},
	})
	require.Equal(t, http.StatusCreated, c.status, string(c.body))
	var node map[string]any
	require.NoError(t, json.Unmarshal(c.body, &node), string(c.body))
	id, _ := node["id"].(string)
	require.NotEmpty(t, id, "id in %s", c.body)

	r := call(t, http.MethodDelete, "/api/v1/entities/"+id, nil)
	require.Equal(t, http.StatusNoContent, r.status, string(r.body))
	q := mustCypher(t, fmt.Sprintf("MATCH (n:SmokeErasure {trace_id:'%s'}) RETURN n", runID))
	assert.Empty(t, q.records)
}

// COMP-kafgraph-13: GET /metrics → 200, contains kafgraph_nodes_total.
func TestCOMP_kafgraph_13(t *testing.T) {
	smokeCase(t, 13)
	r := call(t, http.MethodGet, "/metrics", nil)
	require.Equal(t, http.StatusOK, r.status)
	assert.True(t, strings.Contains(string(r.body), "kafgraph_nodes_total"),
		"no kafgraph_nodes_total in /metrics (%d bytes)", len(r.body))
}

// COMP-kafgraph-14: GET / → 200, HTML contains knowledge-graph shell.
// The shell is the embedded UI, recognised by its title.
func TestCOMP_kafgraph_14(t *testing.T) {
	smokeCase(t, 14)
	r := call(t, http.MethodGet, "/", nil)
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, r.contentType, "text/html")
	assert.Contains(t, string(r.body), "<title>KafGraph</title>")
}

// Every pending case names entries of SPEC/ROADMAP.md that are neither done
// nor deferred: a done entry still listed for a case is a stale skip. Outside
// this repository (a copy of the suite) there is no roadmap to check.
func TestPendingCasesNameOpenRoadmapEntries(t *testing.T) {
	raw, err := os.ReadFile("../../SPEC/ROADMAP.md")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no ../../SPEC/ROADMAP.md: suite runs outside the KafGraph repository")
	}
	require.NoError(t, err)
	status := map[string]string{}
	row := regexp.MustCompile(`^\|\s*(KG-\d+)\s*\|[^|]*\|\s*([^|]*?)\s*\|`)
	for _, line := range strings.Split(string(raw), "\n") {
		if m := row.FindStringSubmatch(line); m != nil {
			status[m[1]] = m[2]
		}
	}
	for n, ids := range pending {
		assert.True(t, n >= 1 && n <= 14, "case %d is not in PLAN.md", n)
		for _, id := range ids {
			s, ok := status[id]
			if !assert.True(t, ok, "case %02d: %s is not in SPEC/ROADMAP.md", n, id) {
				continue
			}
			assert.False(t, strings.HasPrefix(s, "done") || strings.HasPrefix(s, "deferred"),
				"case %02d is pending on %s, which is %q", n, id, s)
		}
	}
}

// ─── helpers ─────────────────────────────────────────────────────────────────

// flatten returns the strings in v, descending into lists and maps.
func flatten(v any) []string {
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch y := x.(type) {
		case string:
			out = append(out, y)
		case []any:
			for _, e := range y {
				walk(e)
			}
		case map[string]any:
			for _, e := range y {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

func contains(vals []string, match func(string) bool) bool {
	for _, s := range vals {
		if match(s) {
			return true
		}
	}
	return false
}

// hasLag reports whether a JSON value carries a consumer lag, at any depth: a
// key "lag" or ending in "_lag"/"Lag" whose value is a number or an object.
func hasLag(v any) bool {
	switch y := v.(type) {
	case map[string]any:
		for k, e := range y {
			isLag := strings.EqualFold(k, "lag") || strings.HasSuffix(strings.ToLower(k), "_lag") || strings.HasSuffix(k, "Lag")
			switch e.(type) {
			case float64, map[string]any:
				if isLag {
					return true
				}
			}
			if hasLag(e) {
				return true
			}
		}
	case []any:
		for _, e := range y {
			if hasLag(e) {
				return true
			}
		}
	}
	return false
}

func recordValues(recs []*neo4j.Record) [][]any {
	out := make([][]any, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.Values)
	}
	return out
}
