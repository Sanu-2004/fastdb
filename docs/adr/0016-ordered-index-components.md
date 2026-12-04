# 0016 — Ordered index components

## Decision

Use one binary scalar encoding for custom query sort and the secondary
index tuple design. The native engine compares keys as unsigned bytes.
Each ascending component is prefix-free, so concatenating components
preserves their lexicographic order. Append the document ID as an
ascending string component to distinguish duplicate values.

| Scalar | Ascending tag | Payload |
|---|---|---|
| Missing | `10` | Empty |
| Null | `11` | Empty |
| False | `12` | Empty |
| True | `13` | Empty |
| Number | `14` | Sign byte and normalized decimal payload |
| String | `15` | UTF-8 bytes, escaping `00` as `00 ff` and terminating with `00 00` |

Hexadecimal bytes are shown in the table. Decimal signs are `00` for
negative, `01` for zero and `02` for positive. Zero has no further payload.
For a nonzero number, write the decimal magnitude biased by 32,768 as
two big-endian bytes, then the significant ASCII digits and one `00`
terminator. The magnitude is the count of coefficient digits plus the
base-ten exponent before trimming coefficient trailing zeroes. The
strict document number limits keep it in range. Complement the
nonzero payload after the sign for negative values to reverse magnitude
and digit order. Equivalent decimal representations have identical keys.

Descending components complement every byte, including the tag and
terminator. Each field's direction is applied independently. Arrays
and objects return `Unsupported` when a scalar component is required.

## Verification and remaining format work

The codec drives in-memory query ordering. Tests compare it with exact
rational comparison and store scoped fixture tuples in the native
index namespace across LSM flush and reopen. The index lifecycle work
will give these components a versioned metadata and entry layout with
stable index IDs, range bounds and native key-size admission.
