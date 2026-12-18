// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

//go:build amd64 || arm64

package dwcas_test

import (
	"fmt"

	"code.hybscloud.com/dwcas"
)

// Reserve one ticket after another caller reserves a batch of four.
func ExampleUint128_AcqRel() {
	// Lo is the next index. Hi counts complete turns.
	const slots = 4
	advance := func(p dwcas.Uint128, n uint64) dwcas.Uint128 {
		i := p.Lo + n
		return dwcas.Uint128{Lo: i % slots, Hi: p.Hi + i/slots}
	}

	cursor := dwcas.New(0, 7)
	want := cursor.LoadRelaxed()

	// The batch changes the generation but leaves the index at zero.
	fmt.Println(cursor.TryAcqRel(want, advance(want, slots)))

	prev, ok := cursor.AcqRel(want, advance(want, 1))
	fmt.Println(prev, ok)

	// Retry once because a ticket in the new generation is acceptable.
	if !ok {
		fmt.Println(cursor.AcqRel(prev, advance(prev, 1)))
	}
	fmt.Println(cursor.LoadRelaxed())
	// Output:
	// true
	// {0 8} false
	// {0 8} true
	// {1 8}
}

// Publish a nonempty byte range by storing its offset and length together.
func ExampleUint128_StoreRelease() {
	buffer := make([]byte, 64)
	published := dwcas.New(0, 0)

	const offset = 8
	n := copy(buffer[offset:], "hello")
	// The reader still sees an empty range.
	fmt.Println(published.LoadAcquire().Hi)

	published.StoreRelease(dwcas.Uint128{Lo: offset, Hi: uint64(n)})
	span := published.LoadAcquire()
	if span.Hi != 0 {
		fmt.Printf("%s\n", buffer[span.Lo:span.Lo+span.Hi])
	}
	// Output:
	// 0
	// hello
}

// Account for padding when advancing to the next offset.
func ExamplePlaceAlignedUint128() {
	off := 7
	buf := make([]byte, off+31)
	fmt.Println(dwcas.CanPlaceAlignedUint128(buf[:off+30], off))

	n, pair := dwcas.PlaceAlignedUint128(buf, off)
	pair.StoreRelaxed(dwcas.Uint128{Lo: 1, Hi: 2})
	off += n
	fmt.Println(pair.LoadRelaxed())
	fmt.Println(dwcas.CanPlaceAlignedUint128(buf, off))
	// Output:
	// false
	// {1 2}
	// false
}
