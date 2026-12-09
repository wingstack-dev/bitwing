# Agent orientation

This repository is public. Every commit is publication, so commit nothing private: no credentials, personal data, internal host names or working notes.

- Read [README.md](README.md) for setup and tests. [DELIVERY.md](DELIVERY.md)
  explains the checks and release decisions. Xwing can run the same development
  workflows when installed.
- Use `bitwing info --for-agent`, `bitwing docs`, and command help to discover the
  product. Use a ticket when work needs durable context or coordination.
- Keep public interfaces, tests, documentation, and changelog entries in sync.
  Test ledger changes against a temporary database.
- Moving a ticket to `in_flight` snapshots its matching repository contracts.
  Record evidence and a delivery decision for each pinned repository.
