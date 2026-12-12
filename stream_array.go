package livetv

import (
	"encoding/json"
	"errors"
)

var errTooManyArrayItems = errors.New("livetv: array exceeds its item limit")

// decodeBoundedArray reads one JSON array element by element and stops after
// limit+1 elements, so a hostile document cannot make the decoder allocate
// every element before the count check runs. It returns errTooManyArrayItems
// when more than limit elements are present.
func decodeBoundedArray[T any](decoder *json.Decoder, limit int) ([]T, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '[' {
		return nil, errors.New("livetv: expected a JSON array")
	}
	var items []T
	for decoder.More() {
		if len(items) >= limit {
			return nil, errTooManyArrayItems
		}
		var item T
		if err := decoder.Decode(&item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	return items, nil
}
