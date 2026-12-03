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

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/scalytics/kafgraph/internal/graph"
	"github.com/scalytics/kafgraph/internal/query"
)

func TestHandshakeSuccess(t *testing.T) {
	// Build a valid handshake request: magic + 4 versions
	var req bytes.Buffer
	binary.Write(&req, binary.BigEndian, BoltMagic)
	binary.Write(&req, binary.BigEndian, BoltVersion4_4) // version 1
	binary.Write(&req, binary.BigEndian, uint32(0))      // version 2
	binary.Write(&req, binary.BigEndian, uint32(0))      // version 3
	binary.Write(&req, binary.BigEndian, uint32(0))      // version 4

	var resp bytes.Buffer
	rw := &readWriter{reader: &req, writer: &resp}

	version, err := Handshake(rw)
	require.NoError(t, err)
	assert.Equal(t, BoltVersion4_4, version)

	// Verify response
	var negotiated uint32
	binary.Read(&resp, binary.BigEndian, &negotiated)
	assert.Equal(t, BoltVersion4_4, negotiated)
}

func TestHandshakeInvalidMagic(t *testing.T) {
	var req bytes.Buffer
	binary.Write(&req, binary.BigEndian, uint32(0xDEADBEEF))

	rw := &readWriter{reader: &req, writer: &bytes.Buffer{}}
	_, err := Handshake(rw)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid bolt magic")
}

func TestHandshakeNoSupportedVersion(t *testing.T) {
	var req bytes.Buffer
	binary.Write(&req, binary.BigEndian, BoltMagic)
	binary.Write(&req, binary.BigEndian, uint32(0x00000300)) // v3.0
	binary.Write(&req, binary.BigEndian, uint32(0x00000200)) // v2.0
	binary.Write(&req, binary.BigEndian, uint32(0))
	binary.Write(&req, binary.BigEndian, uint32(0))

	var resp bytes.Buffer
	rw := &readWriter{reader: &req, writer: &resp}

	version, err := Handshake(rw)
	require.NoError(t, err)
	assert.Equal(t, uint32(0), version) // no version negotiated

	var negotiated uint32
	binary.Read(&resp, binary.BigEndian, &negotiated)
	assert.Equal(t, uint32(0), negotiated)
}

func TestNewBoltServer(t *testing.T) {
	srv, err := NewBoltServer("127.0.0.1:0", nil)
	require.NoError(t, err)
	defer srv.Close()

	assert.NotEmpty(t, srv.Addr())
}

func TestBoltServeAcceptsConnection(t *testing.T) {
	srv, err := NewBoltServer("127.0.0.1:0", nil)
	require.NoError(t, err)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ctx) }()

	// Dial and perform handshake
	conn, err := net.Dial("tcp", srv.Addr())
	require.NoError(t, err)
	defer conn.Close()

	// Send handshake: magic + 4 versions
	binary.Write(conn, binary.BigEndian, BoltMagic)
	binary.Write(conn, binary.BigEndian, BoltVersion4_4)
	binary.Write(conn, binary.BigEndian, uint32(0))
	binary.Write(conn, binary.BigEndian, uint32(0))
	binary.Write(conn, binary.BigEndian, uint32(0))

	// Read negotiated version
	var negotiated uint32
	err = binary.Read(conn, binary.BigEndian, &negotiated)
	require.NoError(t, err)
	assert.Equal(t, BoltVersion4_4, negotiated)

	// Cancel to stop the server
	cancel()
	srv.Close()
}

func TestBoltMessageLoop(t *testing.T) {
	store := newBadgerTestStorage(t)
	g := graph.New(store)
	defer g.Close()

	g.CreateNode("Agent", graph.Properties{"name": "alice"})
	g.CreateNode("Agent", graph.Properties{"name": "bob"})

	exec := query.NewExecutor(g, nil, nil)

	srv, err := NewBoltServer("127.0.0.1:0", exec)
	require.NoError(t, err)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx) //nolint:errcheck

	conn, err := net.Dial("tcp", srv.Addr())
	require.NoError(t, err)
	defer conn.Close()

	// Handshake
	binary.Write(conn, binary.BigEndian, BoltMagic)      //nolint:errcheck
	binary.Write(conn, binary.BigEndian, BoltVersion4_4) //nolint:errcheck
	binary.Write(conn, binary.BigEndian, uint32(0))      //nolint:errcheck
	binary.Write(conn, binary.BigEndian, uint32(0))      //nolint:errcheck
	binary.Write(conn, binary.BigEndian, uint32(0))      //nolint:errcheck

	var negotiated uint32
	require.NoError(t, binary.Read(conn, binary.BigEndian, &negotiated))
	require.Equal(t, BoltVersion4_4, negotiated)

	// Send HELLO
	require.NoError(t, SendMessage(conn, MsgHELLO, map[string]any{"user_agent": "test/1.0"}))
	helloResp, err := DecodeMessage(conn)
	require.NoError(t, err)
	assert.Equal(t, MsgSUCCESS, helloResp.Type)

	// Send RUN
	require.NoError(t, SendMessage(conn, MsgRUN, "MATCH (n:Agent) RETURN n", map[string]any{}))
	runResp, err := DecodeMessage(conn)
	require.NoError(t, err)
	assert.Equal(t, MsgSUCCESS, runResp.Type)

	// Send PULL
	require.NoError(t, SendMessage(conn, MsgPULL, map[string]any{"n": int64(-1)}))

	// Read RECORD messages
	var records int
	for {
		msg, err := DecodeMessage(conn)
		require.NoError(t, err)
		if msg.Type == MsgSUCCESS {
			break
		}
		assert.Equal(t, MsgRECORD, msg.Type)
		records++
	}
	assert.Equal(t, 2, records)

	// Send RESET
	require.NoError(t, SendMessage(conn, MsgRESET))
	resetResp, err := DecodeMessage(conn)
	require.NoError(t, err)
	assert.Equal(t, MsgSUCCESS, resetResp.Type)
}

func TestBoltMessageLoopInvalidQuery(t *testing.T) {
	store := newBadgerTestStorage(t)
	g := graph.New(store)
	defer g.Close()

	exec := query.NewExecutor(g, nil, nil)

	srv, err := NewBoltServer("127.0.0.1:0", exec)
	require.NoError(t, err)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx) //nolint:errcheck

	conn, err := net.Dial("tcp", srv.Addr())
	require.NoError(t, err)
	defer conn.Close()

	// Handshake
	binary.Write(conn, binary.BigEndian, BoltMagic)      //nolint:errcheck
	binary.Write(conn, binary.BigEndian, BoltVersion4_4) //nolint:errcheck
	binary.Write(conn, binary.BigEndian, uint32(0))      //nolint:errcheck
	binary.Write(conn, binary.BigEndian, uint32(0))      //nolint:errcheck
	binary.Write(conn, binary.BigEndian, uint32(0))      //nolint:errcheck

	var negotiated uint32
	require.NoError(t, binary.Read(conn, binary.BigEndian, &negotiated))

	// HELLO
	require.NoError(t, SendMessage(conn, MsgHELLO, map[string]any{}))
	_, err = DecodeMessage(conn)
	require.NoError(t, err)

	// RUN with invalid query
	require.NoError(t, SendMessage(conn, MsgRUN, "INVALID QUERY", map[string]any{}))
	resp, err := DecodeMessage(conn)
	require.NoError(t, err)
	assert.Equal(t, MsgFAILURE, resp.Type)
}

func TestExtractParams(t *testing.T) {
	msg := &BoltMessage{Type: MsgRUN, Fields: []any{"MATCH (n) RETURN n", map[string]any{"x": int64(1)}}}
	params := extractParams(msg)
	assert.Equal(t, int64(1), params["x"])

	// No params field
	msg2 := &BoltMessage{Type: MsgRUN, Fields: []any{"query"}}
	assert.Nil(t, extractParams(msg2))

	// Wrong type
	msg3 := &BoltMessage{Type: MsgRUN, Fields: []any{"query", "not-a-map"}}
	assert.Nil(t, extractParams(msg3))
}

func TestToAnySlice(t *testing.T) {
	result := toAnySlice([]string{"a", "b", "c"})
	assert.Equal(t, []any{"a", "b", "c"}, result)
	assert.Empty(t, toAnySlice(nil))
}

// readWriter combines separate reader and writer for testing.
type readWriter struct {
	reader *bytes.Buffer
	writer *bytes.Buffer
}

func (rw *readWriter) Read(p []byte) (int, error)  { return rw.reader.Read(p) }
func (rw *readWriter) Write(p []byte) (int, error) { return rw.writer.Write(p) }

// --- Compatibility with the official Neo4j drivers (KG-15) ---

// proposal encodes a handshake proposal as clients send it:
// [0, range, minor, major], i.e. major.minor down to major.(minor-range).
func proposal(major, minor, rng byte) uint32 {
	return uint32(rng)<<16 | uint32(minor)<<8 | uint32(major)
}

func handshakeWith(t *testing.T, proposals ...uint32) uint32 {
	t.Helper()
	require.Len(t, proposals, 4)
	var req bytes.Buffer
	binary.Write(&req, binary.BigEndian, BoltMagic) //nolint:errcheck
	for _, p := range proposals {
		binary.Write(&req, binary.BigEndian, p) //nolint:errcheck
	}
	var resp bytes.Buffer
	version, err := Handshake(&readWriter{reader: &req, writer: &resp})
	require.NoError(t, err)
	var written uint32
	require.NoError(t, binary.Read(&resp, binary.BigEndian, &written))
	assert.Equal(t, version, written, "returned and written version differ")
	return version
}

func TestHandshakeAcceptsRangeContaining44(t *testing.T) {
	// What neo4j-go-driver v5.28 sends: manifest marker, 5.8..5.0, 4.4..4.2, 3.0.
	got := handshakeWith(t, 0x000001FF, proposal(5, 8, 8), proposal(4, 4, 2), proposal(3, 0, 0))
	assert.Equal(t, BoltVersion4_4, got)
}

func TestHandshakeRangeAboveContaining44(t *testing.T) {
	// 4.6..4.3 contains 4.4.
	assert.Equal(t, BoltVersion4_4, handshakeWith(t, proposal(4, 6, 3), 0, 0, 0))
}

func TestHandshakeRangesWithout44(t *testing.T) {
	// 5.8..5.0, 4.3..4.0, 4.6..4.5, 3.0: none contains 4.4.
	got := handshakeWith(t, proposal(5, 8, 8), proposal(4, 3, 3), proposal(4, 6, 1), proposal(3, 0, 0))
	assert.Equal(t, uint32(0), got)
}

// openBoltSession starts a Bolt server on g and returns a connection after
// handshake and HELLO.
func openBoltSession(t *testing.T, g *graph.Graph) net.Conn {
	t.Helper()
	srv, err := NewBoltServer("127.0.0.1:0", query.NewExecutor(g, nil, nil))
	require.NoError(t, err)
	t.Cleanup(func() { srv.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx) //nolint:errcheck

	conn, err := net.Dial("tcp", srv.Addr())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	binary.Write(conn, binary.BigEndian, BoltMagic)         //nolint:errcheck
	binary.Write(conn, binary.BigEndian, proposal(4, 4, 2)) //nolint:errcheck
	binary.Write(conn, binary.BigEndian, []uint32{0, 0, 0}) //nolint:errcheck
	var negotiated uint32
	require.NoError(t, binary.Read(conn, binary.BigEndian, &negotiated))
	require.Equal(t, BoltVersion4_4, negotiated)
	require.NoError(t, SendMessage(conn, MsgHELLO, map[string]any{"user_agent": "test/1.0"}))
	hello, err := DecodeMessage(conn)
	require.NoError(t, err)
	require.Equal(t, MsgSUCCESS, hello.Type)
	return conn
}

// runBolt sends RUN and PULL and returns the record fields and the PULL summary.
func runBolt(t *testing.T, conn net.Conn, cypher string) ([][]any, map[string]any) {
	t.Helper()
	require.NoError(t, SendMessage(conn, MsgRUN, cypher, map[string]any{}, map[string]any{}))
	run, err := DecodeMessage(conn)
	require.NoError(t, err)
	require.Equal(t, MsgSUCCESS, run.Type, "RUN %s: %v", cypher, run.Fields)
	require.NoError(t, SendMessage(conn, MsgPULL, map[string]any{"n": int64(-1)}))
	var records [][]any
	for {
		msg, err := DecodeMessage(conn)
		require.NoError(t, err)
		if msg.Type == MsgSUCCESS {
			require.Len(t, msg.Fields, 1)
			summary, ok := msg.Fields[0].(map[string]any)
			require.True(t, ok)
			return records, summary
		}
		require.Equal(t, MsgRECORD, msg.Type)
		require.Len(t, msg.Fields, 1)
		fields, ok := msg.Fields[0].([]any)
		require.True(t, ok)
		records = append(records, fields)
	}
}

func TestBoltPullSummaryCarriesStats(t *testing.T) {
	g := graph.New(newBadgerTestStorage(t))
	conn := openBoltSession(t, g)

	_, summary := runBolt(t, conn, "CREATE (d:Decision {trace_id: 'smoke-1', immutable: true})")
	assert.Equal(t, "w", summary["type"])
	assert.Equal(t, map[string]any{"nodes-created": int64(1), "labels-added": int64(1), "properties-set": int64(2)},
		summary["stats"])

	_, summary = runBolt(t, conn, "MATCH (d:Decision) RETURN d")
	assert.Equal(t, "r", summary["type"])
	assert.NotContains(t, summary, "stats")
}

func TestBoltReturnsNodeStructures(t *testing.T) {
	g := graph.New(newBadgerTestStorage(t))
	_, err := g.CreateNode("Decision", graph.Properties{"trace_id": "smoke-1", "immutable": true})
	require.NoError(t, err)
	conn := openBoltSession(t, g)

	records, _ := runBolt(t, conn, "MATCH (d:Decision) RETURN d")
	require.Len(t, records, 1)
	node, ok := records[0][0].(*BoltMessage)
	require.True(t, ok, "d is %T, not a structure", records[0][0])
	assert.Equal(t, sigNode, node.Type)
	require.Len(t, node.Fields, 3)
	assert.IsType(t, int64(0), node.Fields[0])
	assert.Equal(t, []any{"Decision"}, node.Fields[1])
	assert.Equal(t, map[string]any{"trace_id": "smoke-1", "immutable": true}, node.Fields[2])
}

func TestBoltReturnsRelationshipStructures(t *testing.T) {
	g := graph.New(newBadgerTestStorage(t))
	_, err := g.UpsertNode("alice", "Agent", graph.Properties{"name": "alice"})
	require.NoError(t, err)
	_, err = g.UpsertNode("bob", "Agent", graph.Properties{"name": "bob"})
	require.NoError(t, err)
	_, err = g.CreateEdge("KNOWS", "alice", "bob", graph.Properties{"since": "2020"})
	require.NoError(t, err)
	conn := openBoltSession(t, g)

	records, _ := runBolt(t, conn, "MATCH (a:Agent)-[r:KNOWS]->(b:Agent) RETURN a, r, b")
	require.Len(t, records, 1)
	require.Len(t, records[0], 3)
	a, okA := records[0][0].(*BoltMessage)
	r, okR := records[0][1].(*BoltMessage)
	b, okB := records[0][2].(*BoltMessage)
	require.True(t, okA && okR && okB, "values: %#v", records[0])
	assert.Equal(t, sigRelationship, r.Type)
	require.Len(t, r.Fields, 5)
	assert.IsType(t, int64(0), r.Fields[0])
	assert.Equal(t, a.Fields[0], r.Fields[1], "start node id")
	assert.Equal(t, b.Fields[0], r.Fields[2], "end node id")
	assert.Equal(t, "KNOWS", r.Fields[3])
	assert.Equal(t, map[string]any{"since": "2020"}, r.Fields[4])
	assert.NotEqual(t, a.Fields[0], b.Fields[0])
}

func TestBoltGoodbyeClosesWithoutFailure(t *testing.T) {
	g := graph.New(newBadgerTestStorage(t))
	conn := openBoltSession(t, g)

	require.NoError(t, SendMessage(conn, MsgGOODBYE))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	_, err := DecodeMessage(conn)
	assert.ErrorIs(t, err, io.EOF, "server must close without a reply")
}

func TestBoltValueAcceptsNilProperties(t *testing.T) {
	// After the cluster RPC (JSON), empty properties arrive as untyped nil.
	node := boltValue(map[string]any{"id": "n:A:1", "label": "A", "properties": nil, "createdAt": ""})
	n, ok := node.(*BoltMessage)
	require.True(t, ok, "node is %T", node)
	assert.Equal(t, sigNode, n.Type)
	assert.Equal(t, map[string]any{}, n.Fields[2])

	rel := boltValue(map[string]any{"id": "e:1", "label": "R", "fromId": "a", "toId": "b", "properties": nil, "createdAt": ""})
	r, ok := rel.(*BoltMessage)
	require.True(t, ok, "relationship is %T", rel)
	assert.Equal(t, sigRelationship, r.Type)
	assert.Equal(t, map[string]any{}, r.Fields[4])
}
