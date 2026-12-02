package documents

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	maxDepth       = 64
	maxNumberBytes = 128
	maxExponent    = 10000
)

func strictJSONDecoder(input []byte) (*json.Decoder, error) {
	if !utf8.Valid(input) || !validSurrogates(input) {
		return nil, fastdb.InvalidArgument
	}
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	return decoder, nil
}

func decodeObject(input []byte) (map[string]any, error) {
	decoder, err := strictJSONDecoder(input)
	if err != nil {
		return nil, err
	}
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, fastdb.InvalidArgument
	}
	object, err := readObject(decoder, 1)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fastdb.InvalidArgument
	}
	return object, nil
}

func readObject(decoder *json.Decoder, depth int) (map[string]any, error) {
	object := make(map[string]any)
	for decoder.More() {
		token, err := decoder.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return nil, fastdb.InvalidArgument
		}
		if _, exists := object[name]; exists {
			return nil, fastdb.InvalidArgument
		}
		value, err := readValue(decoder, depth+1)
		if err != nil {
			return nil, err
		}
		object[name] = value
	}
	token, err := decoder.Token()
	if err != nil || token != json.Delim('}') {
		return nil, fastdb.InvalidArgument
	}
	return object, nil
}

func readArray(decoder *json.Decoder, depth int) ([]any, error) {
	values := make([]any, 0)
	for decoder.More() {
		value, err := readValue(decoder, depth+1)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	token, err := decoder.Token()
	if err != nil || token != json.Delim(']') {
		return nil, fastdb.InvalidArgument
	}
	return values, nil
}

func readValue(decoder *json.Decoder, depth int) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, fastdb.InvalidArgument
	}
	switch value := token.(type) {
	case json.Delim:
		if depth > maxDepth {
			return nil, fastdb.LimitExceeded
		}
		switch value {
		case '{':
			return readObject(decoder, depth)
		case '[':
			return readArray(decoder, depth)
		default:
			return nil, fastdb.InvalidArgument
		}
	case json.Number:
		return value, validateNumber(value)
	case nil, string, bool:
		return value, nil
	default:
		return nil, fastdb.InvalidArgument
	}
}

func validateNumber(number json.Number) error {
	text := number.String()
	if len(text) > maxNumberBytes {
		return fastdb.LimitExceeded
	}
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		exponent, err := strconv.Atoi(text[i+1:])
		if err != nil || exponent < -maxExponent || exponent > maxExponent {
			return fastdb.InvalidArgument
		}
	}
	return nil
}

func withinDocumentDepth(value any, depth int) bool {
	switch value := value.(type) {
	case map[string]any:
		if depth > maxDepth {
			return false
		}
		for _, child := range value {
			if !withinDocumentDepth(child, depth+1) {
				return false
			}
		}
	case []any:
		if depth > maxDepth {
			return false
		}
		for _, child := range value {
			if !withinDocumentDepth(child, depth+1) {
				return false
			}
		}
	}
	return true
}

// encoding/json replaces unpaired UTF-16 surrogates, which would otherwise
// change member names, IDs or string values when the document is stored.
func validSurrogates(input []byte) bool {
	for i := 0; i < len(input); i++ {
		if input[i] != '\\' {
			continue
		}
		i++
		if i >= len(input) {
			return false
		}
		if input[i] != 'u' {
			continue
		}
		code, ok := codeUnit(input[i+1:])
		if !ok || (code >= 0xdc00 && code <= 0xdfff) {
			return false
		}
		i += 4
		if code >= 0xd800 && code <= 0xdbff {
			if len(input)-i < 7 || input[i+1] != '\\' || input[i+2] != 'u' {
				return false
			}
			low, ok := codeUnit(input[i+3:])
			if !ok || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

func codeUnit(input []byte) (uint64, bool) {
	if len(input) < 4 {
		return 0, false
	}
	code, err := strconv.ParseUint(string(input[:4]), 16, 16)
	return code, err == nil
}
