# dwcas

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/dwcas.svg)](https://pkg.go.dev/code.hybscloud.com/dwcas)
[![Benchmarks](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml)
[![Codecov](https://codecov.io/gh/hayabusa-cloud/dwcas/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/dwcas)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Go 的 128 位原子加载、存储和比较交换（CAS）操作。

[English](README.md) | **简体中文** | [Español](README.es.md) | [日本語](README.ja.md) | [Français](README.fr.md)

## 概述

环形缓冲区会反复使用同一个槽位。一个 goroutine 读出游标后，等到它准备推进游标时，其他 goroutine 可能已经让游标转了一整圈，回到了原来的索引。

`dwcas` 可以在一次原子操作中同时比较索引和世代号。`Uint128` 包含 `Lo` 和 `Hi` 两个 `uint64` 字段，分别用来保存这两个值。即使索引相同，只要世代号不同，比较就会失败。无锁数据结构可以借此识别槽位的复用，避免 ABA 问题。

## 安装

使用 Go 1.27 或更高版本，目标架构为 [amd64 或 arm64](#支持的架构与后端)。在不支持 FEAT_LSE2 的 arm64 处理器上，构建时请加上 `-tags=dwcas_llsc`。

```bash
go get code.hybscloud.com/dwcas
```

## 示例

### 预留一个序号

这个环形缓冲区有四个槽位，`Lo` 表示下一个槽位的索引，`Hi` 记录游标已转过的圈数。下面依次演示两个调用方从 `{0 7}` 出发的操作。第一个调用方一次预留四个序号，只关心是否成功，因此使用 `TryAcqRel`。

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

这次批量预留让索引回到 0，世代号却已增至 8。第二个调用方执行 `AcqRel`，得到 `{0 8} false`。它也可以接受新一代的序号，于是用 `prev` 重新计算目标值，直接重试一次，无须再次加载。重试成功后，返回的序号是 `{0 8}`，游标前进到 `{1 8}`。

序号只标识位置。环形缓冲区还需要判断上一个使用者何时用完该槽位。[判断是否重试](agents/retry.md) · [测量重试开销](BENCHMARKS.md#cas-retries-under-contention)

### 发布缓冲区中的一段数据

生产者一起发布一段非空数据的字节偏移量（`Lo`）和字节数（`Hi`）。即使生产者已经复制了 `"hello"`，在调用 `StoreRelease` 之前，读者看到的长度仍为零。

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

`LoadAcquire` 读到已发布的数值对后，读者就可以读取写好的数据。在读者读完之前，生产者必须保持这段数据不变。如果 goroutine 之间仅通过这个数值对同步，`-race` 可能会报告缓冲区上的数据竞争，因为这些汇编操作没有竞态检测插桩。

写入整个数值对前，请先确认内存布局。在 [Linux `io_uring` 缓冲区环](https://github.com/torvalds/linux/blob/v6.18/include/uapi/linux/io_uring.h#L816-L836)中，对第一个描述符执行 128 位存储也会覆盖字节偏移量 14 处的 16 位环尾索引。使用 `uring.BufferRing.Add` 写入地址、长度和缓冲区 ID，再调用 `Advance` 发布缓冲区。

## 内存序

`LoadRelaxed` 和 `LoadAcquire` 返回同一时刻的完整数值对。`StoreRelaxed` 和 `StoreRelease` 无条件替换两个字。

所有 CAS 方法都将两个字与 `old` 比较，只有两者都匹配才写入 `new`。`Try` 方法只有在比较不匹配时才返回 `false`。其他方法无论成功与否，都会先返回比较时读到的数值对，再返回表示交换是否成功的布尔值。

| `bool` | `(Uint128, bool)` | 成功 | 不匹配 |
|---|---|---|---|
| `TryRelaxed` | `Relaxed` | relaxed | relaxed |
| `TryAcquire` | `Acquire` | acquire | relaxed |
| `TryRelease` | `Release` | release | relaxed |
| `TryAcqRel` | `AcqRel` | acquire-release | relaxed |

比较不匹配时只保证 relaxed 内存序。返回的数值对可以直接用于下一次比较。若要读取它所描述的数据，请先通过 acquire 操作确认相应的发布。

有些后端提供更强的内存序。amd64 上带锁的 CAS 无论成功与否，至少都提供 acquire-release 语义。arm64 上带 acquire 语义的 CAS 即使比较不匹配也具有 acquire 语义。

### 手动屏障

在 arm64 上，这些屏障在内部共享域（Inner Shareable）内对写回型共享内存的常规访问进行排序。

- `dwcas.BarrierAcquire` 保证先前的读取排在后续的读取和写入之前（`DMB ISHLD`）。
- `dwcas.BarrierRelease` 保证先前的写入排在后续的写入之前（`DMB ISHST`）。如需让先前的读取也排在发布之前，请使用释放存储或成功的释放 CAS。
- `dwcas.BarrierFull` 保证先前的读写都排在后续的读写之前（`DMB ISH`）。

在 amd64 上，这三个函数都是编译器屏障。处理器可以把一次读取重排到对另一地址的先前写入之前。

## 对齐与放置

使用 `dwcas.New(lo, hi)` 创建独立的数值对。接收者必须指向按 16 字节对齐的可写内存。即使是加载或失败的 CAS，也可能写回读到的值。复制 `Uint128` 不会保留对齐保证。并发访问时请使用原子方法。

要在字节切片中放置数值对，`CanPlaceAlignedUint128` 会检查 `off` 是否非负，以及切片从 `off` 起是否至少还剩 31 字节。若条件不满足，`PlaceAlignedUint128` 会触发 panic。成功时，它返回实际占用的字节数（含对齐填充，共 16 至 31 字节）和对齐后的指针。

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

通过 Go 引用保持底层存储和 `*Uint128` 可达。不要将指针转换为 `uintptr` 再转回来。垃圾回收器无法追踪存在 `Lo` 或 `Hi` 中的地址。队列可以将指针保存在可达的切片中，在数值对中保存索引。

默认构建由调用方保证对齐。使用 `-tags=dwcasdebug` 时，如果接收者为 nil 或未对齐，原子方法会触发 panic。

## 支持的架构与后端

`dwcas` 使用 `unsafe` 和汇编。在 amd64 和 arm64 以外的架构上，原子方法和手动屏障都会触发 panic。

- **amd64** 要求处理器支持 `CMPXCHG16B`。CAS 和默认的双字读写都使用 `LOCK CMPXCHG16B`。存储操作在比较不匹配时重试。
- **amd64 加 `-tags=dwcas_avx`** 后，每次独立加载或存储用一条对齐的 `VMOVDQA` 指令访问目标。操作系统须启用 AVX，CPU 须保证在写回型内存中按 16 字节对齐的 16 字节向量访问具有原子性。CAS 保持不变。
- **arm64** 的 CAS 使用 LSE 的 `CASP` 系列指令。默认的双字加载和存储要求 FEAT_LSE2，并使用 Inner 和 Outer 均为 Write-Back 的 Normal 内存，例如 Go 堆内存。acquire 加载在 `LDP` 后执行 `DMB ISHLD`，release 存储在 `STP` 前执行 `DMB ISH`。
- **arm64 加 `-tags=dwcas_llsc`** 后，使用 `LDXP` 或 `LDAXP` 配合 `STXP` 或 `STLXP`。`Try` 只要发现一个字不同就能判定不匹配。加载操作和在不匹配时返回数值对的 CAS 都会通过写回验证两个字。独占预留失效可能导致无限次重试。

## 许可证

[MIT](LICENSE)

©2025 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
