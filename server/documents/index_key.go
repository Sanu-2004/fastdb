package documents

import "encoding/binary"

// An atom is prefix-free, so tuples preserve each field's bytewise order.
// Descending order complements exactly this atom, including its terminator.
func appendIndexAtom(key []byte, rank queryRank, descending bool) []byte {
	start := len(key)
	key = append(key, byte(0x10+rank.kind))
	switch rank.kind {
	case queryNumber:
		key = appendIndexDecimal(key, rank.decimal)
	case queryString:
		for i := 0; i < len(rank.text); i++ {
			key = append(key, rank.text[i])
			if rank.text[i] == 0 {
				key = append(key, 0xff)
			}
		}
		key = append(key, 0, 0)
	}
	if descending {
		complementIndexBytes(key[start:])
	}
	return key
}

func appendIndexDecimal(key []byte, number decimalOrder) []byte {
	// Negative, zero and positive have distinct sign tags. The strict
	// document number limits keep the decimal magnitude within int16 range.
	key = append(key, byte(number.sign+1))
	if number.sign == 0 {
		return key
	}
	start := len(key)
	key = binary.BigEndian.AppendUint16(key, uint16(number.magnitude+(1<<15)))
	key = append(key, number.digits...)
	key = append(key, 0)
	if number.sign < 0 {
		complementIndexBytes(key[start:])
	}
	return key
}

func complementIndexBytes(value []byte) {
	for i := range value {
		value[i] = ^value[i]
	}
}
