# Should the caller retry?

In the [ticket example](../README.md#reserve-a-ticket), a batch moves the cursor from `{0 7}` to `{0 8}`. The index is still zero. What matters is whether the caller can accept a ticket in generation 8.

- **Only generation 7 is valid.** Use `TryAcqRel` if a mismatch ends the attempt. On `false`, the caller reserved nothing.
- **Any generation is valid.** Use `AcqRel` to get the observed pair on a mismatch. Recheck the request against `{0 8}`, then compare against that pair and propose `{1 8}`. Another caller can still win. Only a successful swap reserves the ticket.

The pair returned by `AcqRel` saves a reload, even though the mismatch has relaxed ordering. To read a payload, separately establish that it was [published](../README.md#publish-a-buffer-range) and remains available.

Test both decisions by delaying one caller for a full turn. Check that a stale request cannot move the cursor back to generation 7. If the generation counter wraps while a request is outstanding, the same pair can recur.
