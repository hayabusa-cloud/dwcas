// Package dwcas provides atomic 128-bit loads, stores, and compare-and-swap
// (CAS) on a pair of uint64 values.
//
// A queue can use [Uint128] to hold a slot index in Lo and a generation
// in Hi. Comparing both words detects reuse of the same index with a
// different generation. Use [New] for a standalone pair or
// [PlaceAlignedUint128] for a pair in a byte slice.
//
// # Comparing and retrying
//
// Use [Uint128.TryAcqRel] when only the success flag matters. It returns
// false only if at least one word differs from the expected pair.
//
// [Uint128.AcqRel] also returns the pair observed during the comparison.
// On success, this is the pair that was replaced. On a mismatch, decide
// whether the update still applies. If it does, use the returned pair as
// the next expected value and recompute the replacement from it.
//
// Both forms take their success ordering from the method name. The same
// choice of result is available for [Uint128.Relaxed], [Uint128.Acquire],
// and [Uint128.Release] through [Uint128.TryRelaxed], [Uint128.TryAcquire],
// and [Uint128.TryRelease].
//
// Every mismatch guarantees only relaxed ordering. You can use both words
// for the next comparison. Before reading a payload they describe, use an
// acquire operation that observes its publication.
//
// # Loads, stores, and ordering
//
// [Uint128.LoadRelaxed] and [Uint128.LoadAcquire] return one coherent pair.
// [Uint128.StoreRelaxed] and [Uint128.StoreRelease] replace both words.
// When an acquire load observes a release store, accesses before the store
// are ordered before accesses after the load.
//
// The backends can provide stronger ordering. On amd64, locked CAS has at
// least acquire-release ordering on either outcome. On arm64, CAS methods
// with acquire ordering also acquire on a mismatch.
//
// The pair operations use uninstrumented assembly. Go's race detector may
// report a race on data whose accesses are synchronized solely through the pair.
//
// # Manual barriers
//
// A ring producer can call [BarrierRelease] after writing descriptors and
// before storing the new tail. When returning a buffer for reuse, the producer
// can order both its payload reads and descriptor writes with one release
// store to the tail.
//
// On arm64, [BarrierAcquire], [BarrierRelease], and [BarrierFull] apply to
// the inner-shareable domain. On amd64 all three are compiler barriers.
// They panic on other architectures.
//
// # Alignment
//
// The receiver must point to writable, 16-byte-aligned memory. Default arm64
// loads and stores require Normal memory with Inner and Outer Write-Back
// cacheability, as in the Go heap. Some backends write the observed pair back
// even for a load or a failed CAS.
//
// [New] allocates an aligned pair in Go-managed memory. In a caller-provided
// byte slice, [PlaceAlignedUint128] requires at least 31 bytes starting at a
// valid offset and consumes 16 to 31 bytes, including padding. It panics if
// [CanPlaceAlignedUint128] would return false.
//
// Normal builds leave receiver alignment to the caller. With the dwcasdebug
// build tag, the atomic methods panic on a nil or misaligned receiver.
//
// # Architecture support
//
//   - amd64: CAS uses LOCK CMPXCHG16B. By default, loads use the same instruction
//     and stores retry it on contention.
//   - arm64: default builds target FEAT_LSE2. Relaxed loads and stores use
//     LDP or STP on the receiver. Acquire adds DMB ISHLD after LDP and release
//     adds DMB ISH before STP. CAS uses CASP, CASPA, CASPL, or CASPAL.
//   - Other architectures: atomic methods and manual barriers panic.
//
// On amd64, -tags=dwcas_avx selects one aligned 128-bit VMOVDQA on the receiver
// per standalone load or store. This requires OS-enabled AVX and a CPU that
// guarantees atomic aligned 16-byte vector accesses to write-back memory.
//
// On arm64 without FEAT_LSE2, build with -tags=dwcas_llsc. This backend uses
// exclusive pairs. A load validates its snapshot with a successful write-back.
// A lost reservation can cause unbounded retries. A Try method returns false
// as soon as either word differs.
package dwcas
