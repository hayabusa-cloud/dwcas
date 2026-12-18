# dwcas

Use `dwcas` when two `uint64` values must change together. Check the [CPU and memory requirements](README.md#supported-architectures-and-backends) for the target. The module requires Go 1.27 or later.

- Use `New` for a standalone pair. In a byte slice, [allow 31 bytes](README.md#alignment-and-placement) at the offset and advance by the count from `PlaceAlignedUint128`. Keep the receiver writable, 16-byte aligned and reachable. Use atomic methods for shared access. Keep Go references outside the two integer fields.
- Choose the [CAS result](agents/retry.md) and [success ordering](README.md#memory-ordering) independently. All mismatches guarantee only relaxed ordering.
- To publish a buffer range, initialize the bytes before `StoreRelease`. Read them after `LoadAcquire` observes the publication. Keep the range unchanged until the reader finishes.

From the module root, run `go test -timeout=120s -tags=dwcasdebug -run '^Example' -v .` to check the [examples](example_test.go) with alignment checks enabled.
