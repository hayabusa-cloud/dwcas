# dwcas

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/dwcas.svg)](https://pkg.go.dev/code.hybscloud.com/dwcas)
[![Benchmarks](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml)
[![Codecov](https://codecov.io/gh/hayabusa-cloud/dwcas/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/dwcas)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Go 向けの 128 ビットのアトミックなロード、ストア、比較交換（CAS）。

[English](README.md) | [简体中文](README.zh-CN.md) | [Español](README.es.md) | **日本語** | [Français](README.fr.md)

## 概要

リングバッファでは、同じスロットを何度も使います。あるゴルーチンがカーソルを読み取ってから次に進めようとするまでの間に、カーソルが一周して元のインデックスに戻ることがあります。

`dwcas` を使うと、インデックスと世代番号を一度のアトミック操作で比較できます。`Uint128` は、この二つの値を `uint64` 型のフィールド `Lo` と `Hi` に保持します。インデックスが同じでも世代番号が異なれば比較は失敗します。ロックフリーのデータ構造でスロットの再利用を検出し、ABA 問題を防ぐのに役立ちます。

## インストール

[amd64 または arm64](#対応アーキテクチャとバックエンド) で Go 1.27 以降を使用します。FEAT_LSE2 に対応していない arm64 では、`-tags=dwcas_llsc` を指定してビルドしてください。

```bash
go get code.hybscloud.com/dwcas
```

## 使用例

### チケットを 1 枚予約する

スロットが 4 個のリングで、`Lo` は次のインデックス、`Hi` はカーソルが一周した回数を表します。次の例では、二つの呼び出し元が `{0 7}` を読み取った後の処理を順にたどります。最初の呼び出し元はチケットを 4 枚まとめて予約します。予約の成否だけが必要なので、`TryAcqRel` を使います。

```go
const slots = 4
advance := func(p dwcas.Uint128, n uint64) dwcas.Uint128 {
	i := p.Lo + n
	return dwcas.Uint128{Lo: i % slots, Hi: p.Hi + i/slots}
}

cursor := dwcas.New(0, 7)
want := cursor.LoadRelaxed()
fmt.Println(cursor.TryAcqRel(want, advance(want, slots))) // true

prev, ok := cursor.AcqRel(want, advance(want, 1))
fmt.Println(prev, ok) // {0 8} false
if !ok {
	fmt.Println(cursor.AcqRel(prev, advance(prev, 1))) // {0 8} true
}
fmt.Println(cursor.LoadRelaxed()) // {1 8}
```

一括予約でインデックスは 0 に戻り、世代番号は 8 に進みます。二つ目の呼び出し元が `AcqRel` を実行すると、`{0 8} false` が返ります。新しい世代のチケットでもよいので、再度ロードせずに `prev` から次のペアを計算し直し、もう一度だけ試します。成功すると、予約したチケット `{0 8}` が返り、カーソルは `{1 8}` に進みます。

チケットは位置を示します。そのスロットを前の利用者が使い終えたかどうかは、リング側で別途確認する必要があります。[再試行の判断](agents/retry.md) · [再試行の計測](BENCHMARKS.md#cas-retries-under-contention)

### バッファ内のデータ範囲を公開する

書き手は、空でないデータの先頭オフセット（`Lo`）と長さ（`Hi`）を、どちらもバイト単位でまとめて公開します。`"hello"` のコピーが済んでいても、`StoreRelease` を呼ぶまでは読み手が取得する長さは 0 です。

```go
buffer := make([]byte, 64)
published := dwcas.New(0, 0)

const offset = 8
n := copy(buffer[offset:], "hello")
fmt.Println(published.LoadAcquire().Hi) // 0

published.StoreRelease(dwcas.Uint128{Lo: offset, Hi: uint64(n)})
span := published.LoadAcquire()
if span.Hi != 0 {
	fmt.Printf("%s\n", buffer[span.Lo:span.Lo+span.Hi]) // hello
}
```

`LoadAcquire` が公開されたペアを取得すると、読み手は書き込み済みのバイト列を読めます。書き手は、読み手が読み終えるまでその範囲の内容を変えずに保ちます。このペアだけでゴルーチン間を同期すると、`-race` がバッファの読み書きをデータ競合として報告することがあります。ペアの操作に使うアセンブリコードは競合検出の計測対象外です。

ペア全体を置き換える前に、メモリレイアウトを確認してください。[Linux の `io_uring` の提供バッファ用リング](https://github.com/torvalds/linux/blob/v6.18/include/uapi/linux/io_uring.h#L816-L836)では、先頭の記述子に 128 ビットを書き込むと、先頭から 14 バイトの位置にある 16 ビットの tail も上書きされます。`uring.BufferRing.Add` でアドレス、長さ、バッファ ID を書き込み、`Advance` でバッファを公開します。

## メモリオーダー

`LoadRelaxed` と `LoadAcquire` は整合したペアを返します。`StoreRelaxed` と `StoreRelease` は無条件に両方のワードを置き換えます。

どの CAS メソッドも両方のワードを `old` と比較し、両方が一致した場合にだけ `new` を書き込みます。`Try` メソッドが `false` を返すのは不一致の場合だけです。他の CAS メソッドは、成否にかかわらず比較時に読み取ったペアを返し、二つ目の戻り値で交換の成否を示します。

| `bool` | `(Uint128, bool)` | 成功時 | 不一致時 |
|---|---|---|---|
| `TryRelaxed` | `Relaxed` | relaxed | relaxed |
| `TryAcquire` | `Acquire` | acquire | relaxed |
| `TryRelease` | `Release` | release | relaxed |
| `TryAcqRel` | `AcqRel` | acquire-release | relaxed |

不一致時に保証されるのは relaxed のみです。返されたペアは次の比較にそのまま使えます。そのペアが指すデータを読むときは、acquire 操作でデータの公開を確認してください。

バックエンドによっては、より強い順序が保証されます。amd64 の `LOCK` 付き CAS は成否にかかわらず少なくとも acquire-release の順序を保証します。arm64 で acquire を指定した CAS は不一致時にも acquire として動作します。

### 手動バリア

arm64 では、これらのバリアは内部共有可能ドメイン（Inner Shareable）内で、ライトバック方式の共有メモリへの通常のアクセスを順序付けます。

- `dwcas.BarrierAcquire` は、先行するロードを後続のロードおよびストアより前に順序付けます（`DMB ISHLD`）。
- `dwcas.BarrierRelease` は、先行するストアを後続のストアより前に順序付けます（`DMB ISHST`）。先行するロードも公開前に順序付けるには、release ストアまたは成功した release CAS で公開します。
- `dwcas.BarrierFull` は、先行するすべてのロードとストアを後続のロードとストアより前に順序付けます（`DMB ISH`）。

amd64 では、いずれもコンパイラバリアです。CPU は、先行するストアと、それに続く別アドレスからのロードを並べ替えることがあります。

## アラインメントと配置

単独のペアには `dwcas.New(lo, hi)` を使います。レシーバーは、16 バイト境界にアラインされた書き込み可能なメモリを指す必要があります。ロードや失敗した CAS でも、読み取った値を書き戻す場合があります。`Uint128` をコピーしてもアラインメントの保証は引き継がれません。並行アクセスにはアトミックなメソッドを使ってください。

バイトスライスにペアを配置する場合、`CanPlaceAlignedUint128` は `off` が 0 以上で、その位置からスライスの末尾までに 31 バイト以上残っているかを確認します。この条件を満たさない場合、`PlaceAlignedUint128` は panic します。成功時には、パディングを含む使用バイト数（16～31）とアラインされたポインタを返します。

```go
off := 7
buf := make([]byte, off+31)
fmt.Println(dwcas.CanPlaceAlignedUint128(buf[:off+30], off)) // false

n, pair := dwcas.PlaceAlignedUint128(buf, off)
pair.StoreRelaxed(dwcas.Uint128{Lo: 1, Hi: 2})
off += n
fmt.Println(pair.LoadRelaxed())                     // {1 2}
fmt.Println(dwcas.CanPlaceAlignedUint128(buf, off)) // false
```

スライスの基になる配列と `*Uint128` への参照を Go 側で保持してください。ポインタを `uintptr` に変換してからポインタに戻す操作は避けてください。GC は `Lo` や `Hi` に格納したアドレスを追跡できません。キューでは、到達可能なスライスにポインタを保持し、ペアにはインデックスを格納できます。

通常のビルドでは、呼び出し側がアラインメントを保証します。`-tags=dwcasdebug` を指定すると、レシーバーが nil の場合やアラインメントが正しくない場合にアトミックなメソッドが panic します。

## 対応アーキテクチャとバックエンド

`dwcas` は `unsafe` とアセンブリを使用します。amd64 と arm64 以外のアーキテクチャでは、アトミックなメソッドと手動バリアは panic します。

- **amd64** では `CMPXCHG16B` が必要です。CAS と既定のペアの読み書きには `LOCK CMPXCHG16B` を使います。ストアは比較が不一致なら再試行します。
- **amd64 で `-tags=dwcas_avx` を指定**すると、単独のロードとストアはそれぞれアラインされた `VMOVDQA` 1 命令で対象を読み書きします。OS が AVX を有効にし、CPU がライトバックメモリに対して 16 バイト境界にアラインされた 16 バイトのベクトルアクセスの原子性を保証する必要があります。CAS は変わりません。
- **arm64** の CAS には LSE の `CASP` 命令群を使います。既定のペアのロードとストアには FEAT_LSE2 と、Go のヒープと同じく Inner と Outer がともに Write-Back の Normal メモリが必要です。acquire ロードでは `LDP` の後に `DMB ISHLD` を、release ストアでは `STP` の前に `DMB ISH` を実行します。
- **arm64 で `-tags=dwcas_llsc` を指定**すると、`LDXP` または `LDAXP` と `STXP` または `STLXP` を組み合わせて使います。`Try` は片方のワードが異なるだけで不一致と判断できます。ロードと、不一致時にペアを返す CAS は、両方のワードを書き戻して検証します。排他予約が失われると、再試行回数に上限はありません。

## ライセンス

[MIT](LICENSE)

©2025 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
