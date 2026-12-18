# dwcas

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/dwcas.svg)](https://pkg.go.dev/code.hybscloud.com/dwcas)
[![Benchmarks](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/dwcas/actions/workflows/benchmarks.yml)
[![Codecov](https://codecov.io/gh/hayabusa-cloud/dwcas/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/dwcas)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Atomic 128-bit loads, stores, and compare-and-swap (CAS) for Go.

**English** | [简体中文](README.zh-CN.md) | [Español](README.es.md) | [日本語](README.ja.md) | [Français](README.fr.md)

## Overview

A ring buffer reuses its slots. Between reading the cursor and trying to advance it, a goroutine can miss a full turn of the ring and see the same index again.

`dwcas` lets you compare the index and its generation in one atomic operation. A `Uint128` holds both values in its two `uint64` words, `Lo` and `Hi`. A different generation makes the comparison fail even when the index matches, helping lock-free data structures detect reuse (the ABA problem).

## Installation

Use Go 1.27 or later on [amd64 or arm64](#supported-architectures-and-backends). On arm64 without FEAT_LSE2, build with `-tags=dwcas_llsc`.

```bash
go get code.hybscloud.com/dwcas
```

## Examples

### Reserve a ticket

In this four-slot ring, `Lo` is the next index and `Hi` counts complete turns. The example steps through two callers starting at `{0 7}`. The first reserves four tickets with `TryAcqRel`. It only needs to know whether the reservation succeeded.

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

The batch leaves the index at zero but advances the generation to 8. The second caller’s `AcqRel` returns `{0 8} false`. A ticket in the new generation is acceptable, so the caller recomputes the next pair from `prev` and retries once without another load. The successful call returns the ticket `{0 8}` and advances the cursor to `{1 8}`.

A ticket identifies a position. The ring still needs a way to tell when the previous user has finished with that slot. [Deciding whether to retry](agents/retry.md) · [Measuring retries](BENCHMARKS.md#cas-retries-under-contention)

### Publish a buffer range

The producer publishes the byte offset (`Lo`) and length (`Hi`) of a nonempty payload together. Until `StoreRelease`, the reader sees a length of zero even though the producer has already copied `"hello"`.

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

Once `LoadAcquire` observes the published pair, the reader can read the initialized bytes. The producer keeps that range unchanged until the reader finishes. If goroutines synchronize only through the pair, `-race` may report a race on the buffer because the assembly is uninstrumented.

Check the layout before replacing a whole pair. In a [Linux `io_uring` buffer ring](https://github.com/torvalds/linux/blob/v6.18/include/uapi/linux/io_uring.h#L816-L836), a 128-bit store to the first descriptor would also overwrite the 16-bit tail at byte offset 14. Use `uring.BufferRing.Add` to write the address, length, and buffer ID, then `Advance` to publish them.

## Memory ordering

`LoadRelaxed` and `LoadAcquire` return a coherent pair. `StoreRelaxed` and `StoreRelease` replace both words unconditionally.

All CAS methods compare both words with `old` and store `new` only on a match. The `Try` methods return `false` only on a mismatch. The other methods return the observed pair on either outcome, followed by the success flag.

| `bool` | `(Uint128, bool)` | Success | Mismatch |
|---|---|---|---|
| `TryRelaxed` | `Relaxed` | relaxed | relaxed |
| `TryAcquire` | `Acquire` | acquire | relaxed |
| `TryRelease` | `Release` | release | relaxed |
| `TryAcqRel` | `AcqRel` | acquire-release | relaxed |

A mismatch guarantees only relaxed ordering. You can reuse the observed pair in a comparison. To read a payload it describes, use an acquire operation that observes its publication.

Some backends provide stronger ordering. Locked CAS on amd64 provides at least acquire-release ordering on both outcomes. On arm64, CAS methods with acquire ordering also acquire on a mismatch.

### Manual barriers

On arm64, these barriers order ordinary accesses to write-back shared memory within the inner-shareable domain.

- `dwcas.BarrierAcquire` orders earlier loads before later loads and stores (`DMB ISHLD`).
- `dwcas.BarrierRelease` orders earlier stores before later stores (`DMB ISHST`). To order earlier reads as well, publish with a release store or a successful release CAS.
- `dwcas.BarrierFull` orders earlier loads and stores before later loads and stores (`DMB ISH`).

On amd64 all three act as compiler barriers. The CPU may reorder a load with an earlier store to a different address.

## Alignment and placement

Use `dwcas.New(lo, hi)` for a standalone pair. The receiver must point to writable, 16-byte-aligned memory. Even a load or a failed CAS may write back the observed value. Copying a `Uint128` does not preserve the alignment guarantee. Use the atomic methods for concurrent access.

For a pair in a byte slice, `CanPlaceAlignedUint128` checks that `off` is nonnegative and at least 31 bytes remain in the slice from `off`. `PlaceAlignedUint128` panics if this check fails. It returns the number of bytes used (16 to 31, including padding) and the aligned pointer.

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

Keep the backing storage and the `*Uint128` reachable through Go references. Do not convert the pointer to `uintptr` and back. The garbage collector cannot trace addresses stored in `Lo` or `Hi`. A queue can keep pointers in a reachable slice and store indices in the pair.

Normal builds leave alignment to the caller. With `-tags=dwcasdebug`, atomic methods panic on a nil or misaligned receiver.

## Supported architectures and backends

`dwcas` uses `unsafe` and assembly. On architectures other than amd64 and arm64, atomic methods and manual barriers panic.

- **amd64** requires `CMPXCHG16B`. CAS and default pair accesses use `LOCK CMPXCHG16B`. Stores retry on a mismatch.
- **amd64 with `-tags=dwcas_avx`** uses one aligned `VMOVDQA` per standalone load or store. The OS must enable AVX and the CPU must guarantee atomic aligned 16-byte vector accesses to write-back memory. CAS is unchanged.
- **arm64** uses the LSE `CASP` family for CAS. Default pair loads and stores require FEAT_LSE2 and Normal memory with Inner and Outer Write-Back cacheability, as on the Go heap. Acquire loads add `DMB ISHLD` after `LDP`. Release stores add `DMB ISH` before `STP`.
- **arm64 with `-tags=dwcas_llsc`** uses `LDXP` or `LDAXP` with `STXP` or `STLXP`. A `Try` mismatch needs only one differing word. Loads and CAS methods that return a mismatched pair validate both words by writing them back. A lost reservation can cause unbounded retries.

## License

[MIT](LICENSE)

©2025 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
