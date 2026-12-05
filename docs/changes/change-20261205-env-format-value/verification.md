---
change: change-20261205-env-format-value
role: verification
---

<!-- lifecycle is owned by change.md -->

# Verification

## Verification

- `go test ./cmd/credproxy/` — pass（value 形式のテスト 4 件を追加）
- `go test ./...` — pass
- `go test ./architecture` — pass（consumer 固有の意味を持ち込んでいない）
- 実バイナリ `/tmp` で build して確認:
  - broker 不在で `env --format value` → `rc=1`、stdout 空、stderr は broker endpoint の名前だけ
  - broker 不在で `env --format json` → `rc=0`、stdout 空（従来どおり）
  - `env --format yaml` → `--format must be sh, json or value`
