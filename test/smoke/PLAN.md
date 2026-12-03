# Component Smoke Test Plan — KafGraph

**Image:** `ghcr.io/scalytics/kafgraph:latest`
**Swagger / OpenAPI:** `http://localhost:7474/openapi.json` (REST facade). Native Bolt v4 on `:7687` — tested via `github.com/neo4j/neo4j-go-driver/v5`. Browser UI at `http://localhost:7474/`.

## Foundational tests (run against bp-001 Ops Foundation)

| ID | Test | Method | Endpoint / Action | Assertion |
|----|------|--------|-------------------|-----------|
| COMP-kafgraph-01 | HTTP liveness | GET | `http://localhost:7474/health` | 200, `{"status":"ok"}` |
| COMP-kafgraph-02 | HTTP readiness | GET | `http://localhost:7474/ready` | 200, reports Kafka consumer lag |
| COMP-kafgraph-03 | Bolt handshake | Bolt | driver connect `bolt://localhost:7687` | session established within 5s |
| COMP-kafgraph-04 | version | Bolt | `CALL dbms.components()` | response contains `KafGraph` component, semver |
| COMP-kafgraph-05 | write decision node | Bolt | `CREATE (:Decision {trace_id:'smoke-<ts>', immutable:true})` | 1 node created |
| COMP-kafgraph-06 | read decision node | Bolt | `MATCH (d:Decision {trace_id:'smoke-<ts>'}) RETURN d` | 1 row, `immutable=true` |
| COMP-kafgraph-07 | audit trail append | Kafka | produce to `ops.agent.decisions`, then query KafGraph after 10s | node with matching `trace_id` appears |
| COMP-kafgraph-08 | reflection endpoint | GET | `http://localhost:7474/api/v1/reflections` | 200, array with cycle types daily/weekly/monthly |
| COMP-kafgraph-09 | trigger reflection | POST | `http://localhost:7474/api/v1/reflections/run` body `{"cycle":"daily"}` | 202, returns `job_id` |
| COMP-kafgraph-10 | reflection result | GET | `http://localhost:7474/api/v1/reflections/jobs/<id>` | 200, terminal `status` within 60s |
| COMP-kafgraph-11 | schema lineage query | Bolt | `MATCH (s:Schema)-[:EVOLVED_FROM]->(p:Schema) RETURN count(*)` | >= 0, query executes without error |
| COMP-kafgraph-12 | GDPR erasure | DELETE | `http://localhost:7474/api/v1/entities/<id>` | 204, follow-up query returns 0 rows |
| COMP-kafgraph-13 | prometheus metrics | GET | `http://localhost:7474/metrics` | 200, contains `kafgraph_nodes_total` |
| COMP-kafgraph-14 | browser UI | GET | `http://localhost:7474/` | 200, HTML contains knowledge-graph shell |

## Claims covered

| Claim | Source datasheet | Proven by test IDs |
|-------|-----------------|--------------------|
| "Knowledge graph + reflection + audit trail" | bp-001 | COMP-kafgraph-05, COMP-kafgraph-07, COMP-kafgraph-08 |
| "KafGraph ready for audit" | bp-001 | COMP-kafgraph-07 |
| "Full Audit Trail — Every transformation, every agent decision, every schema version" | bp-002 | COMP-kafgraph-07, COMP-kafgraph-11 |
| "Immutable audit trail, schema lineage, GDPR-ready erasure" | bp-002 | COMP-kafgraph-05, COMP-kafgraph-11, COMP-kafgraph-12 |
| "Knowledge graph, reflection engine, audit queries" | bp-003 | COMP-kafgraph-03, COMP-kafgraph-08, COMP-kafgraph-09 |
| "Daily/weekly/monthly reflection cycles" | bp-003 | COMP-kafgraph-08, COMP-kafgraph-09, COMP-kafgraph-10 |
| "Immutable audit trail. Replay any decision. Prove source provenance." | bp-003 | COMP-kafgraph-06, COMP-kafgraph-07 |

## Implementation notes

- Test framework: Go + testify + `neo4j-go-driver/v5` (Bolt) + `net/http` (REST)
- Requires: bp-001 deployed; KafGraph pointed at pre-provisioned `ops.agent.decisions`
- Immutability assertion relies on KafGraph server-side constraint rejecting UPDATE on `Decision.immutable=true`; test attempts update and expects server error
- Cleanup: `MATCH (n {trace_id:'smoke-<ts>'}) DETACH DELETE n` for nodes created with the smoke trace prefix
- Reflection run uses `cycle=daily` with a small sample window configured via Helm test-mode values
