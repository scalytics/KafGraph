# Smoke contract (distribution plan COMP-kafgraph-01 to -14)

This suite runs the component smoke plan of the distribution against a running
KafGraph: HTTP with `net/http`, Bolt with the official Neo4j Go driver
(`neo4j-go-driver/v5`), as the plan prescribes. Roadmap entry: KG-01 in
[SPEC/ROADMAP.md](../../SPEC/ROADMAP.md).

## Source of the plan

[PLAN.md](PLAN.md) is an unchanged copy of
`sao/tests/smoke/components/kafgraph/PLAN.md` at tag
`pre-consolidation-2026-11-30` (commit `1f6fe6e67`) of
`scalytics/LASCARIS-distribution`, git blob
`b624f914ae2ad1372e18f3079a912b958417e0ba`. Check it with
`git hash-object test/smoke/PLAN.md`. The distribution removed `sao/` from
`main` on 2026-11-30 (`a46cca945`). The plan changes only together with the
distribution.

## Run

```bash
make test-smoke
```

Without a target, the suite builds `./cmd/kafgraph` from this repository with
the version stamp of `make build` (`git describe --tags`) and starts it on free
local ports with a temporary data directory. If a run fails, the end of the
server log is printed.

| Variable | Meaning |
|---|---|
| `KAFGRAPH_SMOKE_HTTP_URL`, `KAFGRAPH_SMOKE_BOLT_URL` | test a running KafGraph instead, e.g. `http://localhost:7474` and `bolt://localhost:7687`; set both or neither |
| `KAFGRAPH_SMOKE_KAFKA_BROKERS` | brokers for case 07 |
| `KAFGRAPH_SMOKE_STRICT=1` | run every case, including pending ones (KG-13: all 14 pass without skips) |
| `KAFGRAPH_SMOKE_KEEP=1` | keep the data directory and log of the local instance |

## Pending cases

A case KafGraph does not pass yet is skipped with the roadmap entries that
make it pass (`pending` in [harness_test.go](harness_test.go)). Each entry
removes itself there once it is done; a case runs when its list is empty.
Cases that query over Bolt also wait on KG-15. `TestPendingCasesNameOpenRoadmapEntries`
fails if a pending case names an entry that is missing, done or deferred.

`pending` reflects this checkout, not the version of an external target. To
measure a deployed KafGraph against the whole plan, set
`KAFGRAPH_SMOKE_STRICT=1`. Case 07 also needs a Kafka broker.

The suite is its own Go module, so the Bolt driver is not a dependency of the
KafGraph binary.
