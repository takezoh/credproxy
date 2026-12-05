---
id: change-20261205-env-format-value
kind: change
title: Print one route value for callers that read stdout as the credential
status: done
created: '2026-12-05'
profile: sdd@1
intent: A consumer that takes stdout as the secret itself (a sandbox credential command)
  otherwise has to parse the sh exports or the JSON. Add a delivery format that prints
  the value of exactly one selected variable, and fails instead of printing anything
  when the selection is ambiguous, the value is empty, or the broker cannot answer.
outcomes:
- '`credproxy env --format value` prints the one selected variable''s value and nothing
  else.'
- An ambiguous selection, an empty value, an unreachable broker or a failing route
  exits non-zero with stdout empty.
- The sh and json formats keep their output and their quiet shell-startup degradation.
scope:
- cmd/credproxy/env.go
- cmd/credproxy/env_test.go
- README.md
- docs/changes/change-20261205-env-format-value/
non_goals:
- Changing how routes are defined, discovered or resolved
- Changing the sh or json output
- Printing more than one variable in value format
change_classes:
- capability
governance:
  gate: auto
  reasons: []
members:
- role: requirements
  path: changes/change-20261205-env-format-value/requirements.md
  required: true
- role: implementation
  path: changes/change-20261205-env-format-value/implementation.md
  required: true
- role: verification
  path: changes/change-20261205-env-format-value/verification.md
  required: true
evidence_refs:
- type: test
  ref: go test ./...
- type: test
  ref: go test ./architecture
- type: test
  ref: go test ./cmd/credproxy/ -run TestEnvCmd_valueFormat
- type: command
  ref: go vet ./cmd/credproxy
promotion:
- action: none
  reason: A format inside the existing env delivery surface; no responsibility, boundary
    or invariant changes.
unresolved_decisions: []
tags: []
owners: []
relations:
- {type: conformsTo, target: design-credential-broker}
source_paths:
- cmd/credproxy/env.go
- cmd/credproxy/env_test.go
- README.md
summary: env に --format value を足し、1 変数の値だけを stdout に出す。選択の誤り・空値・broker 不達はエラーにする。
updated: '2026-12-05'
promotion_applied_at: '2026-12-05T11:10:18.509209+00:00'
closure:
  closed_at: '2026-12-05T11:10:25.609945+00:00'
  content_hash: sha256:a58470abf037f684a7171671ed6d7d34e44e0c4d4f3cd65c79130ee5e08ab8ec
---

## Summary

`credproxy env` は shell への export（`sh`）と JSON を出す。stdout をそのまま credential
として使う呼び出し元（sbx の custom secret の `--command`）は、どちらの形式でもホスト側に
parser を要する。`--format value` は選択した 1 変数の値だけを出し、選び方が曖昧なとき・値が
空のとき・broker に届かないときに、空の credential を成功として返さない。

## Notes

- `--format value` は `--strict` を暗黙に有効にする。`env` 本来の「broker が無ければ何も
  出さず exit 0」は shell の起動向けであり、stdout を credential として保存する呼び出し元には
  そのまま使えない。
- エラーは route 名と理由だけを出し、値は stdout にも stderr にも出さない。
