---
change: change-20261205-env-format-value
role: implementation
---

<!-- lifecycle is owned by change.md -->

# Implementation

## Implementation

- `parseEnvOptions` の `--format` に `value` を加え、`value` のとき `strict` を立てる。
- `writeEnv` は `value` を `writeValue` へ分岐する。`writeValue` は `len(env) != 1` と空値
  をエラーにし、値だけを改行付きで stdout へ出す。
- テストは既存の broker を立てる helper（`startBrokerRoutes`）を使い、値だけが出ること、
  2 変数の選択・空値・broker 不在がエラーになることを確かめる。
- README の usage と説明に `--format value` と、quiet な縮退の例外であることを書く。
