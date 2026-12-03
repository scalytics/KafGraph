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

// Package smoke runs the distribution's component smoke plan for KafGraph
// (PLAN.md, cases COMP-kafgraph-01 to -14) against a running KafGraph, over
// HTTP and over Bolt with the official Neo4j Go driver.
//
// Target: KAFGRAPH_SMOKE_HTTP_URL and KAFGRAPH_SMOKE_BOLT_URL. Without them,
// TestMain builds ./cmd/kafgraph of this repository like `make build` and
// starts it on free local ports with a temporary data directory.
//
// A case KafGraph does not pass yet is skipped with the roadmap entries that
// make it pass (see pending). KAFGRAPH_SMOKE_STRICT=1 runs every case.
package smoke

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/require"
)

// pending maps a case number of PLAN.md to the entries in SPEC/ROADMAP.md
// that make the case pass. An entry removes itself here once it is done; the
// case runs when its list is empty. Cases that query over Bolt also wait on
// KG-15, because the official driver cannot connect before it.
var pending = map[int][]string{
	1:  {"KG-06"},
	2:  {"KG-06"},
	3:  {"KG-15"},
	4:  {"KG-07", "KG-15"},
	5:  {"KG-15"},
	6:  {"KG-15"},
	7:  {"KG-11"},
	8:  {"KG-10"},
	9:  {"KG-10"},
	10: {"KG-10"},
	11: {"KG-15"},
	12: {"KG-09", "KG-15"},
	13: {"KG-08"},
}

type target struct {
	httpURL string
	boltURL string
	kafka   string
	strict  bool
}

var (
	tgt        target
	runID      = "smoke-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	httpClient = &http.Client{Timeout: 10 * time.Second}
	// created is set before a case writes nodes with trace_id runID.
	created bool
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	tgt = target{
		httpURL: strings.TrimRight(os.Getenv("KAFGRAPH_SMOKE_HTTP_URL"), "/"),
		boltURL: os.Getenv("KAFGRAPH_SMOKE_BOLT_URL"),
		kafka:   os.Getenv("KAFGRAPH_SMOKE_KAFKA_BROKERS"),
		strict:  os.Getenv("KAFGRAPH_SMOKE_STRICT") == "1",
	}
	var local *instance
	switch {
	case tgt.httpURL != "" && tgt.boltURL != "":
	case tgt.httpURL == "" && tgt.boltURL == "":
		var err error
		local, err = startLocal()
		if err != nil {
			fmt.Fprintln(os.Stderr, "smoke:", err)
			return 1
		}
	default:
		fmt.Fprintln(os.Stderr, "smoke: set both KAFGRAPH_SMOKE_HTTP_URL and KAFGRAPH_SMOKE_BOLT_URL, or neither")
		return 2
	}
	fmt.Fprintf(os.Stderr, "smoke: target http=%s bolt=%s run=%s strict=%t\n", tgt.httpURL, tgt.boltURL, runID, tgt.strict)
	code := m.Run()
	cleanup()
	if local != nil {
		local.stop(code != 0)
	}
	return code
}

// instance is a KafGraph started by this suite.
type instance struct {
	cmd     *exec.Cmd
	exited  chan error
	tmp     string
	logPath string
	logFile *os.File
}

// startLocal builds KafGraph from this repository with the version stamp of
// `make build` and starts it on free local ports.
func startLocal() (*instance, error) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "kafgraph-smoke-")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*instance, error) {
		_ = os.RemoveAll(tmp)
		return nil, err
	}

	version := "dev"
	if out, err := exec.Command("git", "-C", root, "describe", "--tags", "--always", "--dirty").Output(); err == nil {
		version = strings.TrimSpace(string(out))
	}
	bin := filepath.Join(tmp, "kafgraph")
	build := exec.Command("go", "build",
		"-ldflags", "-X github.com/scalytics/kafgraph/internal/config.Version="+version,
		"-o", bin, "./cmd/kafgraph")
	build.Dir = root
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return fail(fmt.Errorf("build kafgraph: %w", err))
	}

	ports, err := freePorts(2)
	if err != nil {
		return fail(err)
	}
	httpPort, boltPort := ports[0], ports[1]
	in := &instance{tmp: tmp, logPath: filepath.Join(tmp, "kafgraph.log"), exited: make(chan error, 1)}
	if in.logFile, err = os.Create(in.logPath); err != nil {
		return fail(err)
	}
	in.cmd = exec.Command(bin)
	in.cmd.Dir = root // compliance rules are read from ./rules
	in.cmd.Env = append(os.Environ(),
		"KAFGRAPH_HOST=127.0.0.1",
		"KAFGRAPH_PORT="+strconv.Itoa(httpPort),
		"KAFGRAPH_BOLT_PORT="+strconv.Itoa(boltPort),
		"KAFGRAPH_DATA_DIR="+filepath.Join(tmp, "data"),
	)
	in.cmd.Stdout, in.cmd.Stderr = in.logFile, in.logFile
	dieWithParent(in.cmd)
	if err := in.cmd.Start(); err != nil {
		_ = in.logFile.Close()
		return fail(fmt.Errorf("start kafgraph: %w", err))
	}
	go func() { in.exited <- in.cmd.Wait() }()

	tgt.httpURL = fmt.Sprintf("http://127.0.0.1:%d", httpPort)
	tgt.boltURL = fmt.Sprintf("bolt://127.0.0.1:%d", boltPort)
	deadline := time.Now().Add(60 * time.Second)
	for _, port := range ports {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		for {
			select {
			case err := <-in.exited:
				in.exited <- err
				in.stop(true)
				return nil, fmt.Errorf("kafgraph exited during startup: %v", err)
			default:
			}
			conn, err := net.DialTimeout("tcp", addr, time.Second)
			if err == nil {
				_ = conn.Close()
				break
			}
			if time.Now().After(deadline) {
				in.stop(true)
				return nil, fmt.Errorf("kafgraph did not listen on %s within 60s", addr)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	return in, nil
}

// stop ends KafGraph and removes its data. With dump, it first prints the
// end of the server log, so a failed run in CI keeps its diagnostics.
func (in *instance) stop(dump bool) {
	_ = in.cmd.Process.Signal(os.Interrupt)
	select {
	case <-in.exited:
	case <-time.After(10 * time.Second):
		_ = in.cmd.Process.Kill()
		<-in.exited
	}
	_ = in.logFile.Close()
	if dump {
		if b, err := os.ReadFile(in.logPath); err == nil {
			const tail = 8 << 10
			if len(b) > tail {
				b = b[len(b)-tail:]
			}
			fmt.Fprintf(os.Stderr, "smoke: end of kafgraph log:\n%s\n", b)
		}
	}
	if os.Getenv("KAFGRAPH_SMOKE_KEEP") == "" {
		_ = os.RemoveAll(in.tmp)
	} else {
		fmt.Fprintln(os.Stderr, "smoke: kept", in.tmp)
	}
}

// freePorts returns n distinct free local ports. All listeners stay open
// until every port is chosen, so no port is handed out twice.
func freePorts(n int) ([]int, error) {
	ports := make([]int, 0, n)
	for i := 0; i < n; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		defer func() { _ = l.Close() }()
		ports = append(ports, l.Addr().(*net.TCPAddr).Port)
	}
	return ports, nil
}

// smokeCase starts case n of PLAN.md. It skips a pending case with its
// roadmap entries, unless KAFGRAPH_SMOKE_STRICT=1.
func smokeCase(t *testing.T, n int) {
	t.Helper()
	if ids := pending[n]; len(ids) > 0 && !tgt.strict {
		t.Skipf("COMP-kafgraph-%02d pending: %s (SPEC/ROADMAP.md)", n, strings.Join(ids, ", "))
	}
}

// ─── HTTP ────────────────────────────────────────────────────────────────────

type httpResult struct {
	status      int
	contentType string
	body        []byte
}

func call(t *testing.T, method, path string, body any) httpResult {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, tgt.httpURL+path, rd)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	require.NoError(t, err, "%s %s", method, path)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return httpResult{status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), body: b}
}

// ─── Bolt ────────────────────────────────────────────────────────────────────

type cypherResult struct {
	records []*neo4j.Record
	summary neo4j.ResultSummary
}

func newDriver(t *testing.T) neo4j.DriverWithContext {
	t.Helper()
	d, err := neo4j.NewDriverWithContext(tgt.boltURL, neo4j.NoAuth())
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	return d
}

// cypher runs one auto-commit query (RUN + PULL) and returns all records and
// the summary.
func cypher(ctx context.Context, d neo4j.DriverWithContext, query string) (cypherResult, error) {
	s := d.NewSession(ctx, neo4j.SessionConfig{})
	defer func() { _ = s.Close(ctx) }()
	res, err := s.Run(ctx, query, nil)
	if err != nil {
		return cypherResult{}, err
	}
	recs, err := res.Collect(ctx)
	if err != nil {
		return cypherResult{}, err
	}
	sum, err := res.Consume(ctx)
	if err != nil {
		return cypherResult{}, err
	}
	return cypherResult{records: recs, summary: sum}, nil
}

func mustCypher(t *testing.T, query string) cypherResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := cypher(ctx, newDriver(t), query)
	require.NoError(t, err, "cypher: %s", query)
	return r
}

// cleanup removes what the run created, with the query of PLAN.md.
func cleanup() {
	if !created {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	d, err := neo4j.NewDriverWithContext(tgt.boltURL, neo4j.NoAuth())
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoke: cleanup:", err)
		return
	}
	defer func() { _ = d.Close(ctx) }()
	q := fmt.Sprintf("MATCH (n {trace_id:'%s'}) DETACH DELETE n", runID)
	if _, err := cypher(ctx, d, q); err != nil {
		fmt.Fprintf(os.Stderr, "smoke: cleanup %q: %v\n", q, err)
	}
}
