package dwcas

import "unsafe"

// New returns a 16-byte-aligned *Uint128 initialized with lo and hi.
//
// Keep the returned Go pointer reachable. Do not convert it to uintptr
// and back. Copying the value does not guarantee 16-byte alignment.
func New(lo, hi uint64) *Uint128 {
	// The backing object has Uint128's natural alignment. At most
	// 16 - Alignof(Uint128{}) bytes precede the next 16-byte boundary.
	var storage struct {
		_ [16 - unsafe.Alignof(Uint128{})]byte
		Uint128
	}
	_, p := placeAligned(unsafe.Pointer(&storage))
	*p = Uint128{Lo: lo, Hi: hi}
	return p
}

// CanPlaceAlignedUint128 reports whether off is nonnegative and at least
// 31 bytes remain in p starting at off. This allows up to 15 bytes of
// alignment padding followed by a 16-byte [Uint128].
func CanPlaceAlignedUint128(p []byte, off int) bool {
	if off < 0 || off > len(p) {
		return false
	}
	return len(p)-off >= 31
}

// PlaceAlignedUint128 returns the number of bytes consumed from off and a
// 16-byte-aligned pointer into p at or after off. The count is 16 to 31 bytes,
// including alignment padding.
//
// It panics if [CanPlaceAlignedUint128] would return false.
//
// Safety notes:
//   - The returned pointer refers to p's backing array. Keep p reachable.
//   - Do not convert the returned pointer to uintptr and back.
func PlaceAlignedUint128(p []byte, off int) (n int, u128 *Uint128) {
	if !CanPlaceAlignedUint128(p, off) {
		panic("dwcas: PlaceAlignedUint128: insufficient space")
	}

	return placeAligned(unsafe.Add(unsafe.Pointer(unsafe.SliceData(p)), off))
}

func placeAligned(start unsafe.Pointer) (int, *Uint128) {
	pad := -uintptr(start) & 15
	return int(pad) + 16, (*Uint128)(unsafe.Add(start, pad))
}
