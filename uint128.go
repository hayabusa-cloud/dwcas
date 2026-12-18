// ©Hayabusa Cloud Co., Ltd. 2025. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package dwcas

import "code.hybscloud.com/dwcas/internal/arch"

// Uint128 is a pair of 64-bit words that can be loaded, stored, or compared
// and swapped atomically.
//
// Layout is stable and contiguous in memory:
//
//	word 0: Lo
//	word 1: Hi
//
// The garbage collector can reclaim a Go object whose address is stored only
// in Lo or Hi. A queue can keep pointers in a reachable slice and store a
// slot index and generation in the pair.
//
// Receivers must be non-nil and point to writable, 16-byte-aligned memory.
// Default arm64 loads and stores require Normal memory with Inner and Outer
// Write-Back cacheability, as in the Go heap. The amd64 dwcas_avx backend
// also requires write-back memory. A load or failed comparison may write
// back the value it observes. Use the methods for concurrent access to the
// pair. They panic on architectures other than amd64 and arm64.
//
// Helpers:
//   - [New] allocates a 16-byte-aligned pair.
//   - For placing a *Uint128 into a byte buffer, use [CanPlaceAlignedUint128] and
//     [PlaceAlignedUint128].
type Uint128 struct {
	Lo uint64
	Hi uint64
}

// LoadAcquire atomically loads the pair with acquire ordering.
func (p *Uint128) LoadAcquire() Uint128 {
	checkAligned(p)
	return arch.LoadAcquire((*arch.Pair)(p))
}

// StoreRelease atomically stores value with release ordering.
func (p *Uint128) StoreRelease(value Uint128) {
	checkAligned(p)
	arch.StoreRelease((*arch.Pair)(p), value)
}

// TryRelaxed atomically stores new and returns true if *p equals old.
// Otherwise it returns false.
// Success and failure have relaxed ordering.
func (p *Uint128) TryRelaxed(old, new Uint128) bool {
	checkAligned(p)
	return arch.TryRelaxed((*arch.Pair)(p), old, new)
}

// TryAcquire atomically stores new and returns true if *p equals old.
// Otherwise it returns false.
// Success has acquire ordering and failure has relaxed ordering.
func (p *Uint128) TryAcquire(old, new Uint128) bool {
	checkAligned(p)
	return arch.TryAcquire((*arch.Pair)(p), old, new)
}

// TryRelease atomically stores new and returns true if *p equals old.
// Otherwise it returns false.
// Success has release ordering and failure has relaxed ordering.
func (p *Uint128) TryRelease(old, new Uint128) bool {
	checkAligned(p)
	return arch.TryRelease((*arch.Pair)(p), old, new)
}

// TryAcqRel atomically stores new and returns true if *p equals old.
// Otherwise it returns false.
// Success has acquire-release ordering and failure has relaxed ordering.
func (p *Uint128) TryAcqRel(old, new Uint128) bool {
	checkAligned(p)
	return arch.TryAcqRel((*arch.Pair)(p), old, new)
}

// Relaxed atomically replaces *p with new if *p equals old.
// It returns the observed pair and whether the swap succeeded.
// Success and failure have relaxed ordering.
func (p *Uint128) Relaxed(old, new Uint128) (prev Uint128, swapped bool) {
	checkAligned(p)
	prev, swapped = arch.Cas128Relaxed((*arch.Pair)(p), old, new)
	return
}

// Acquire atomically replaces *p with new if *p equals old.
// It returns the observed pair and whether the swap succeeded.
// Success has acquire ordering and failure has relaxed ordering.
func (p *Uint128) Acquire(old, new Uint128) (prev Uint128, swapped bool) {
	checkAligned(p)
	prev, swapped = arch.Cas128Acquire((*arch.Pair)(p), old, new)
	return
}

// Release atomically replaces *p with new if *p equals old.
// It returns the observed pair and whether the swap succeeded.
// Success has release ordering and failure has relaxed ordering.
func (p *Uint128) Release(old, new Uint128) (prev Uint128, swapped bool) {
	checkAligned(p)
	prev, swapped = arch.Cas128Release((*arch.Pair)(p), old, new)
	return
}

// AcqRel atomically replaces *p with new if *p equals old.
// It returns the observed pair and whether the swap succeeded.
// Success has acquire-release ordering and failure has relaxed ordering.
//
// After a mismatch, prev can serve as the expected pair for a retry.
// Use [Uint128.TryAcqRel] if only the success flag matters.
func (p *Uint128) AcqRel(old, new Uint128) (prev Uint128, swapped bool) {
	checkAligned(p)
	prev, swapped = arch.Cas128AcqRel((*arch.Pair)(p), old, new)
	return
}
