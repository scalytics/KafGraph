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

// Package server implements the Bolt v4 protocol handshake and HTTP API.
package server

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"net"

	"github.com/scalytics/kafgraph/internal/cluster"
	"github.com/scalytics/kafgraph/internal/query"
)

const (
	// BoltMagic is the Bolt protocol magic preamble (0x6060B017).
	BoltMagic uint32 = 0x6060B017

	// BoltVersion4_4 represents Bolt protocol version 4.4.
	BoltVersion4_4 uint32 = 0x00000404
)

// BoltServer handles Bolt v4 protocol connections.
type BoltServer struct {
	listener net.Listener
	addr     string
	exec     cluster.QueryExecutor
}

// NewBoltServer creates a new BoltServer listening on the given address.
// The executor is optional; pass nil for handshake-only mode.
func NewBoltServer(addr string, exec cluster.QueryExecutor) (*BoltServer, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("bolt listen: %w", err)
	}
	return &BoltServer{listener: ln, addr: addr, exec: exec}, nil
}

// Addr returns the address the server is listening on.
func (s *BoltServer) Addr() string {
	return s.listener.Addr().String()
}

// Handshake reads the Bolt protocol handshake from a connection and responds
// with the negotiated version. Returns the negotiated version or an error.
func Handshake(conn io.ReadWriter) (uint32, error) {
	// Read magic preamble (4 bytes)
	var magic uint32
	if err := binary.Read(conn, binary.BigEndian, &magic); err != nil {
		return 0, fmt.Errorf("read magic: %w", err)
	}
	if magic != BoltMagic {
		return 0, fmt.Errorf("invalid bolt magic: 0x%08X", magic)
	}

	// Read 4 proposed versions (4 bytes each = 16 bytes)
	versions := make([]uint32, 4)
	for i := range versions {
		if err := binary.Read(conn, binary.BigEndian, &versions[i]); err != nil {
			return 0, fmt.Errorf("read version %d: %w", i, err)
		}
	}

	// Negotiate: accept the first proposal that includes 4.4.
	negotiated := uint32(0)
	for _, v := range versions {
		if offers44(v) {
			negotiated = BoltVersion4_4
			break
		}
	}

	// Respond with negotiated version
	if err := binary.Write(conn, binary.BigEndian, negotiated); err != nil {
		return 0, fmt.Errorf("write version: %w", err)
	}

	return negotiated, nil
}

// offers44 reports whether a handshake proposal includes Bolt 4.4. A proposal
// is [0, range, minor, major] and stands for major.minor down to
// major.(minor-range); drivers offer 4.4 as a range, e.g. 4.4..4.2.
func offers44(v uint32) bool {
	major, minor, rng := v&0xFF, (v>>8)&0xFF, (v>>16)&0xFF
	return major == 4 && minor >= 4 && minor <= 4+rng
}

// Serve accepts connections in a loop until the context is canceled.
func (s *BoltServer) Serve(ctx context.Context) error {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil // clean shutdown
			default:
				return fmt.Errorf("bolt accept: %w", err)
			}
		}
		go s.handleConn(conn)
	}
}

func (s *BoltServer) handleConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	version, err := Handshake(conn)
	if err != nil {
		log.Printf("bolt handshake error: %v", err)
		return
	}
	if version == 0 {
		log.Printf("bolt: no supported version negotiated")
		return
	}
	log.Printf("bolt: negotiated version %d.%d", version>>8, version&0xFF)

	if s.exec == nil {
		return // handshake-only mode
	}

	// Full message loop
	s.messageLoop(conn)
}

func (s *BoltServer) messageLoop(conn net.Conn) {
	for {
		msg, err := DecodeMessage(conn)
		if err != nil {
			return // connection closed or error
		}

		switch msg.Type {
		case MsgHELLO:
			// Accept any auth in v1
			meta := map[string]any{"server": "KafGraph/1.0", "connection_id": "bolt-1"}
			if err := SendMessage(conn, MsgSUCCESS, meta); err != nil {
				return
			}

		case MsgRUN:
			if len(msg.Fields) < 1 {
				sendFailure(conn, "missing query")
				continue
			}
			cypher, ok := msg.Fields[0].(string)
			if !ok {
				sendFailure(conn, "query must be string")
				continue
			}
			params := extractParams(msg)
			rs, err := s.exec.Execute(cypher, params)
			if err != nil {
				sendFailure(conn, err.Error())
				continue
			}
			// Send SUCCESS with column metadata
			meta := map[string]any{"fields": toAnySlice(rs.Columns)}
			if err := SendMessage(conn, MsgSUCCESS, meta); err != nil {
				return
			}
			// Wait for PULL, then stream records
			pullMsg, err := DecodeMessage(conn)
			if err != nil {
				return
			}
			if pullMsg.Type == MsgPULL {
				for _, row := range rs.Rows {
					record := make([]any, len(rs.Columns))
					for i, col := range rs.Columns {
						record[i] = boltValue(row[col])
					}
					if err := SendMessage(conn, MsgRECORD, record); err != nil {
						return
					}
				}
				if err := SendMessage(conn, MsgSUCCESS, pullSummary(rs.Stats)); err != nil {
					return
				}
			}

		case MsgGOODBYE:
			return

		case MsgRESET:
			if err := SendMessage(conn, MsgSUCCESS, map[string]any{}); err != nil {
				return
			}

		default:
			sendFailure(conn, fmt.Sprintf("unknown message type: 0x%02X", msg.Type))
		}
	}
}

// pullSummary is the metadata of the SUCCESS after PULL: the query type, and
// the update counters if the statement changed the graph.
func pullSummary(stats query.Stats) map[string]any {
	if len(stats) == 0 {
		return map[string]any{"type": "r"}
	}
	counters := make(map[string]any, len(stats))
	for k, n := range stats {
		counters[k] = n
	}
	return map[string]any{"type": "w", "stats": counters}
}

// boltValue converts a result value for the wire. The executor represents
// nodes and edges as maps (see query.nodeToMap and query.edgeToMap); Bolt
// drivers expect Node and Relationship structures. Lists and other maps are
// converted element by element.
func boltValue(v any) any {
	switch val := v.(type) {
	case []any:
		out := make([]any, len(val))
		for i, e := range val {
			out[i] = boltValue(e)
		}
		return out
	case map[string]any:
		if s, ok := nodeStruct(val); ok {
			return s
		}
		if s, ok := relationshipStruct(val); ok {
			return s
		}
		out := make(map[string]any, len(val))
		for k, e := range val {
			out[k] = boltValue(e)
		}
		return out
	default:
		return v
	}
}

// nodeStruct converts a node map {id, label, properties, createdAt} into a
// Bolt Node structure.
func nodeStruct(m map[string]any) (*BoltMessage, bool) {
	if len(m) != 4 {
		return nil, false
	}
	id, ok1 := m["id"].(string)
	label, ok2 := m["label"].(string)
	props, ok3 := propsOf(m["properties"])
	_, ok4 := m["createdAt"].(string)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return nil, false
	}
	labels := []any{}
	if label != "" {
		labels = append(labels, label)
	}
	return &BoltMessage{Type: sigNode, Fields: []any{boltID(id), labels, boltProps(props)}}, true
}

// relationshipStruct converts an edge map {id, label, fromId, toId,
// properties, createdAt} into a Bolt Relationship structure.
func relationshipStruct(m map[string]any) (*BoltMessage, bool) {
	if len(m) != 6 {
		return nil, false
	}
	id, ok1 := m["id"].(string)
	label, ok2 := m["label"].(string)
	from, ok3 := m["fromId"].(string)
	to, ok4 := m["toId"].(string)
	props, ok5 := propsOf(m["properties"])
	_, ok6 := m["createdAt"].(string)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		return nil, false
	}
	return &BoltMessage{
		Type:   sigRelationship,
		Fields: []any{boltID(id), boltID(from), boltID(to), label, boltProps(props)},
	}, true
}

// propsOf reads the properties of a node or edge map. Empty properties can be
// a nil map, or untyped nil after the cluster RPC (JSON).
func propsOf(v any) (map[string]any, bool) {
	if v == nil {
		return nil, true
	}
	p, ok := v.(map[string]any)
	return p, ok
}

// boltProps returns properties for the wire; a nil map becomes an empty one.
func boltProps(p map[string]any) map[string]any {
	if p == nil {
		return map[string]any{}
	}
	return p
}

// boltID maps a KafGraph ID (a string) to the integer ID Bolt 4.4 requires:
// the FNV-1a hash, non-negative. The same KafGraph ID always gives the same
// integer, so a relationship's start and end match its nodes.
func boltID(id string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	return int64(h.Sum64() & 0x7FFFFFFFFFFFFFFF) //nolint:gosec // masked to 63 bits
}

func sendFailure(conn net.Conn, message string) {
	_ = SendMessage(conn, MsgFAILURE, map[string]any{
		"code":    "Neo.ClientError.Statement.SyntaxError",
		"message": message,
	})
}

func extractParams(msg *BoltMessage) map[string]any {
	if len(msg.Fields) < 2 {
		return nil
	}
	if m, ok := msg.Fields[1].(map[string]any); ok {
		return m
	}
	return nil
}

func toAnySlice(ss []string) []any {
	result := make([]any, len(ss))
	for i, s := range ss {
		result[i] = s
	}
	return result
}

// Close stops the BoltServer.
func (s *BoltServer) Close() error {
	return s.listener.Close()
}
