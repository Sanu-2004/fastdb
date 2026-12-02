package documents

import (
	"encoding/json"
	"math/big"
	"strconv"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func compareNumbers(a, b json.Number) (int, bool) {
	left, leftOK := new(big.Rat).SetString(string(a))
	right, rightOK := new(big.Rat).SetString(string(b))
	if !leftOK || !rightOK {
		return 0, false
	}
	return left.Cmp(right), true
}

// The strict decoder already bounds the coefficient and the exponent.
func decimalParts(number json.Number) (*big.Int, int) {
	coefficient := string(number)
	exponent := 0
	if i := strings.IndexAny(coefficient, "eE"); i >= 0 {
		exponent, _ = strconv.Atoi(coefficient[i+1:])
		coefficient = coefficient[:i]
	}
	if i := strings.IndexByte(coefficient, '.'); i >= 0 {
		exponent -= len(coefficient) - i - 1
		coefficient = coefficient[:i] + coefficient[i+1:]
	}
	digits, _ := new(big.Int).SetString(coefficient, 10)
	return digits, exponent
}

func addDecimal(a, b json.Number) (json.Number, error) {
	left, leftExponent := decimalParts(a)
	right, rightExponent := decimalParts(b)
	exponent := min(leftExponent, rightExponent)
	if leftExponent != rightExponent {
		if leftExponent < rightExponent {
			right, left = left, right
		}
		gap := max(leftExponent, rightExponent) - exponent
		power := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(gap)), nil)
		left.Mul(left, power)
	}
	return formatDecimal(left.Add(left, right), exponent)
}

func formatDecimal(coefficient *big.Int, exponent int) (json.Number, error) {
	if coefficient.Sign() == 0 {
		return json.Number("0"), nil
	}
	sign, digits := "", coefficient.String()
	if digits[0] == '-' {
		sign, digits = "-", digits[1:]
	}
	trimmed := strings.TrimRight(digits, "0")
	exponent += len(digits) - len(trimmed)
	digits = trimmed

	budget := maxNumberBytes - len(sign)
	if plain, ok := decimalMantissa(digits, exponent, budget); ok {
		return json.Number(sign + plain), nil
	}
	storedExponent := max(-maxExponent, min(maxExponent, exponent))
	suffix := "e" + strconv.Itoa(storedExponent)
	if mantissa, ok := decimalMantissa(digits, exponent-storedExponent, budget-len(suffix)); ok {
		return json.Number(sign + mantissa + suffix), nil
	}
	return "", fastdb.LimitExceeded
}

func decimalMantissa(digits string, exponent, budget int) (string, bool) {
	point := len(digits) + exponent
	switch {
	case point <= 0 && len(digits)+2-point <= budget:
		return "0." + strings.Repeat("0", -point) + digits, true
	case exponent >= 0 && point <= budget:
		return digits + strings.Repeat("0", exponent), true
	case point > 0 && point < len(digits) && len(digits)+1 <= budget:
		return digits[:point] + "." + digits[point:], true
	default:
		return "", false
	}
}
