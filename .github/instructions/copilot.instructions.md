# dwcas Copilot Instructions

## Package Overview

For callers, see the [usage guide](../../AGENTS.md). When changing `dwcas`, check both CAS result forms against the [ordering contract](../../README.md#memory-ordering).

## Architecture

### amd64 Implementation
- CAS and the default pair loads and stores use `LOCK CMPXCHG16B`. An unconditional store retries on a mismatch.
- With `dwcas_avx`, standalone loads and stores use aligned 128-bit `VMOVDQA` on the receiver. The target must guarantee atomic aligned 16-byte vector accesses to write-back memory and the OS must enable AVX. Ordinary write-back memory supplies acquire and release ordering.

### arm64 Implementation
- Default builds target FEAT_LSE2. Aligned 128-bit relaxed loads and stores use LDP and STP. Acquire loads add DMB ISHLD after LDP. Release stores add DMB ISH before STP.
- On LSE, both result forms use CASP, CASPA, CASPL, or CASPAL according to the method's ordering.
- With `dwcas_llsc`, loads and pair-returning mismatches validate both sampled words with a successful store-exclusive. A boolean mismatch needs only one differing word.

## Memory Ordering Semantics

The method name selects ordering on success for both CAS forms. Every mismatch guarantees only relaxed ordering. A failed comparison still returns a coherent pair when the caller requests one.

| Method | Successful CAS |
|--------|---------|
| `Relaxed` | Atomic pair update without additional ordering |
| `Acquire` | A successful CAS orders subsequent reads and writes |
| `Release` | A successful CAS orders preceding reads and writes |
| `AcqRel` | Both acquire and release |

## Critical Review Points

### Alignment
- Atomic receivers require writable, 16-byte-aligned memory. Default arm64 loads and stores also require Normal memory with Inner and Outer Write-Back cacheability.
- `New(lo, hi)` returns an aligned pointer. A copy of the value has no such guarantee.
- `PlaceAlignedUint128(p, off)` requires a nonnegative offset with at least 31 bytes remaining in `len(p)`. Its count includes padding.

### Pointer Provenance
- Use `unsafe.Add()` (Go 1.17+) not uintptr arithmetic
- Maintains pointer provenance for go vet compliance

### Assembly Correctness
- amd64: `LOCK CMPXCHG16B` atomically compares RDX:RAX with memory, swaps with RCX:RBX
- arm64: Register pairs must be consecutive even-odd (X0-X1, X2-X3)
- Pair-returning methods return a coherent previous value on either outcome. Each `Try` method returns only success or failure.

## Common Issues to Flag

1. **Non-atomic access to Uint128**: Read and write a shared pair through its atomic methods. Direct field access is fine for private snapshots.
2. **Alignment violations**: Pointer must be 16-byte aligned
3. **arm64 ordering**: Verify the CAS or exclusive sequence implements the requested success ordering
4. **Register clobbering**: Follow the Go assembly ABI for the target architecture

## Testing Requirements

- The race detector cannot see the assembly synchronization. Check the publication and reuse protocol as well.
- Contention tests verify atomicity under concurrent access
- Cross-architecture builds: amd64, arm64, riscv64, loong64 (stubs)
