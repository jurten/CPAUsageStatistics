package runtime

import (
	"encoding/json"
	"fmt"
)

func marshalOK(value any) ([]byte, error) {
	result, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{OK: true, Result: result})
}

func marshalError(code, message string, status int) []byte {
	raw, err := json.Marshal(envelope{
		OK:    false,
		Error: &envelopeError{Code: code, Message: message, HTTPStatus: status},
	})
	if err != nil {
		return []byte(fmt.Sprintf(`{"ok":false,"error":{"code":"plugin_error","message":%q}}`, err.Error()))
	}
	return raw
}
