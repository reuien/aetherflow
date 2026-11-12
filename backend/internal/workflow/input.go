package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
)

var ErrInvalidInput = errors.New("invalid workflow input")

type InputValidationCode string

const (
	InputCodeRequired InputValidationCode = "required"
	InputCodeUnknown  InputValidationCode = "unknown"
	InputCodeType     InputValidationCode = "type_mismatch"
)

type InputValidationError struct {
	Code     InputValidationCode
	Field    string
	Expected string
}

func (validationError InputValidationError) Error() string {
	if validationError.Expected != "" {
		return fmt.Sprintf("input field %q: %s (expected %s)", validationError.Field, validationError.Code, validationError.Expected)
	}
	return fmt.Sprintf("input field %q: %s", validationError.Field, validationError.Code)
}

type InputValidationErrors []InputValidationError

func (validationErrors InputValidationErrors) Error() string {
	messages := make([]string, 0, len(validationErrors))
	for _, validationError := range validationErrors {
		messages = append(messages, validationError.Error())
	}
	return fmt.Sprintf("%s: %s", ErrInvalidInput, strings.Join(messages, "; "))
}

func (validationErrors InputValidationErrors) Is(target error) bool {
	return target == ErrInvalidInput
}

// ValidateInput checks runtime values against a workflow's declared input contract.
func ValidateInput(definition Definition, input map[string]any) error {
	fields := make([]string, 0, len(definition.Input))
	for field := range definition.Input {
		fields = append(fields, field)
	}
	sort.Strings(fields)

	validationErrors := make(InputValidationErrors, 0)
	for _, field := range fields {
		expected := definition.Input[field]
		value, exists := input[field]
		if !exists || value == nil {
			validationErrors = append(validationErrors, InputValidationError{Code: InputCodeRequired, Field: field, Expected: expected})
			continue
		}
		if !matchesInputType(value, expected) {
			validationErrors = append(validationErrors, InputValidationError{Code: InputCodeType, Field: field, Expected: expected})
		}
	}

	unknownFields := make([]string, 0)
	for field := range input {
		if _, declared := definition.Input[field]; !declared {
			unknownFields = append(unknownFields, field)
		}
	}
	sort.Strings(unknownFields)
	for _, field := range unknownFields {
		validationErrors = append(validationErrors, InputValidationError{Code: InputCodeUnknown, Field: field})
	}
	if len(validationErrors) > 0 {
		return validationErrors
	}
	return nil
}

func matchesInputType(value any, expected string) bool {
	switch expected {
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "integer":
		return isInteger(value)
	case "number":
		return isNumber(value)
	case "object":
		return reflect.ValueOf(value).Kind() == reflect.Map
	case "array":
		kind := reflect.ValueOf(value).Kind()
		return kind == reflect.Array || kind == reflect.Slice
	default:
		return false
	}
}

func isInteger(value any) bool {
	switch number := value.(type) {
	case json.Number:
		_, err := number.Int64()
		return err == nil
	case float64:
		return !math.IsNaN(number) && !math.IsInf(number, 0) && math.Trunc(number) == number
	case float32:
		return !float32IsSpecial(number) && float32(math.Trunc(float64(number))) == number
	}
	kind := reflect.ValueOf(value).Kind()
	return kind >= reflect.Int && kind <= reflect.Int64 || kind >= reflect.Uint && kind <= reflect.Uint64
}

func isNumber(value any) bool {
	switch number := value.(type) {
	case json.Number:
		_, err := number.Float64()
		return err == nil
	case float64:
		return !math.IsNaN(number) && !math.IsInf(number, 0)
	case float32:
		return !float32IsSpecial(number)
	}
	kind := reflect.ValueOf(value).Kind()
	return kind >= reflect.Int && kind <= reflect.Int64 || kind >= reflect.Uint && kind <= reflect.Uint64
}

func float32IsSpecial(number float32) bool {
	return math.IsNaN(float64(number)) || math.IsInf(float64(number), 0)
}
