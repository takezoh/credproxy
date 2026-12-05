---
change: change-20261205-env-format-value
role: requirements
---

<!-- lifecycle is owned by change.md -->

# Requirements

## Requirements

- `credproxy env --format value` は、選択された 1 変数の値だけを stdout に出す。
- 選択が 1 変数でないとき、値が空のとき、broker に届かないとき、route が失敗したときは、
  stdout に何も出さずに非ゼロで終わる。
- `--format value` は `--strict` を暗黙に有効にする（空のまま成功する経路を持ち込まない）。
- `sh` と `json` の出力、および broker 不在時の quiet な縮退は変えない。
- エラーに値（secret）を含めない。
