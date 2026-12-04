# KafGraph — Roadmap

This file is the single source of planned work for KafGraph. A human decides
what goes in. Every piece of work starts with an entry here; its branch is
named after the entry (`kg-NN-short-name`) and starts from current `main`:
one entry, one branch, one worktree, one pull request. New ideas become a row
here, not a branch. Entries that depend on each other do not run in parallel.
After the merge, the branch and worktree are deleted and the entry is set to
`done`.

Status values: `open`, `in progress`, `merged, proof pending (KG-NN)`, `done`,
`deferred`. `merged, proof pending (KG-NN)` means the code is merged and entry
KG-NN proves the "Done when" criterion; only KG-NN may start on it, every
other dependent entry waits.

The phase history up to Phase 8 is in [PLAN.md](PLAN.md).

## Release v1.1.0: ready for the distribution

Goal: KafGraph passes the distribution's component smoke plan for KafGraph
(cases COMP-kafgraph-01 to -14) and meets the distribution's release-gate
contract: one CI workflow on `main` that covers every artefact (Go, Helm
chart, compose files, multi-arch image).

The smoke plan is `sao/tests/smoke/components/kafgraph/PLAN.md` at tag
`pre-consolidation-2026-11-30` of the distribution repository. On 2026-11-30
the distribution removed `sao/` and `components/kafgraph` from `main` (v1.0.1
keep list). The plan is copied unchanged to
[test/smoke/PLAN.md](../test/smoke/PLAN.md); `make test-smoke` runs it.

| ID | Item | Status | Depends on | Done when |
|----|------|--------|------------|-----------|
| KG-00 | Roadmap and factory config (`SPEC/ROADMAP.md`, `.swfactory.yaml`) | done (#46) | – | merged to `main` |
| KG-01 | Smoke contract as E2E suite: all 14 cases of the distribution smoke plan; cases not supported yet are skipped with their roadmap ID | done (#49) | KG-00 | suite runs in CI; every skip names a KG entry |
| KG-02 | Dockerfile builds for the target platform (`TARGETOS`/`TARGETARCH` instead of `GOARCH=amd64`) | merged (#48), proof pending (KG-03) | KG-00 | `docker buildx build --platform linux/amd64,linux/arm64` yields a binary of the matching architecture in both images |
| KG-03 | CI covers every artefact: `helm lint deploy/helm/kafgraph`, `docker compose config` for the compose files in `deploy/`, image build for amd64 and arm64 without push | open | KG-02 | CI green on `main` with these steps |
| KG-04 | `docker.yml` publishes only after green CI for the tagged commit, as a multi-arch image | open | KG-03 | a tag on a red commit publishes nothing; a published tag is a manifest list with amd64 and arm64 |
| KG-05 | Branch protection on `main`: pull request and green CI required (repository admin) | open | KG-03 | protection active |
| KG-06 | `GET /health` and `GET /ready`; readiness reports ingest status and lag (COMP-kafgraph-01, -02) | open | KG-01 | cases 01 and 02 pass |
| KG-07 | `CALL dbms.components()` returns the component KafGraph with its semver (COMP-kafgraph-04) | open | KG-01, KG-15 | case 04 passes |
| KG-08 | Graph metrics on `/metrics`, including `kafgraph_nodes_total` (COMP-kafgraph-13) | open | KG-01 | case 13 passes |
| KG-09 | Erasure endpoint `DELETE /api/v1/entities/{id}`: 204, a follow-up query returns 0 rows (COMP-kafgraph-12) | open | KG-01, KG-15 | case 12 passes |
| KG-10 | Reflection API v1: `GET /api/v1/reflections`, `POST /api/v1/reflections/run` (202 with `job_id`), `GET /api/v1/reflections/jobs/{id}` (COMP-kafgraph-08 to -10) | open | KG-01 | cases 08 to 10 pass |
| KG-11 | Ingest of topic `ops.agent.decisions` into `Decision` nodes with `trace_id` (COMP-kafgraph-07) | open | KG-01 | case 07 passes |
| KG-12 | TLS for HTTP and Bolt, configurable, off by default; Helm values for it | open | KG-03 | E2E test over TLS passes; `helm lint` green with TLS values |
| KG-13 | `CHANGELOG.md`, docs in sync, tag `v1.1.0` and GitHub Release. A human sets the tag: it publishes to ghcr.io | open | KG-01, KG-04, KG-05, KG-06, KG-07, KG-08, KG-09, KG-10, KG-11, KG-12, KG-15 | release exists; all 14 smoke cases pass without skips |
| KG-14 | Handover to the distribution (work happens in the distribution repo): subtree-sync to `v1.1.0`, PROVENANCE, DEVIATIONS, CI workflow name in `components.yaml`, distribution smoke test implements the plan, consumers checked | open | KG-13 | distribution release candidate with KafGraph `v1.1.0`, smoke passed |
| KG-15 | Bolt works with the official Neo4j driver (`neo4j-go-driver/v5`): the handshake accepts a version range that contains 4.4, the PULL summary carries `stats` counters, nodes are returned as Bolt node structures (COMP-kafgraph-03, -05, -06, -11) | done (#51) | KG-01 | cases 03, 05, 06 and 11 pass |

## Later

| ID | Item | Status | Depends on | Done when |
|----|------|--------|------------|-----------|
| KG-20 | Encryption at rest | deferred | – | to be specified |
| KG-21 | OpenTelemetry tracing | deferred | – | to be specified |
| KG-22 | Load tests | deferred | – | to be specified |
