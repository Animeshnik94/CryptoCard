// Package validator wraps go-playground/validator and translates its output
// into domain field violations, so a handler never has to interpret library
// specific error types.
package validator

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"

	govalidator "github.com/go-playground/validator/v10"
	"github.com/shopspring/decimal"

	"github.com/cryptocard/backend/internal/domain"
)

// Validator validates request structs.
type Validator struct {
	v *govalidator.Validate
}

// New builds a validator with the project's custom rules registered.
func New() (*Validator, error) {
	v := govalidator.New(govalidator.WithRequiredStructEnabled())

	// Report the JSON field name rather than the Go field name, so the client
	// can map a violation straight onto the field it sent.
	v.RegisterTagNameFunc(func(field reflect.StructField) string {
		name := strings.SplitN(field.Tag.Get("json"), ",", 2)[0]
		if name == "" || name == "-" {
			return field.Name
		}
		return name
	})

	registrations := []struct {
		tag string
		fn  govalidator.Func
	}{
		{"strongpassword", validateStrongPassword},
		{"decimalpositive", validateDecimalPositive},
		{"decimalnonnegative", validateDecimalNonNegative},
		{"assetcode", validateAssetCode},
		{"network", validateNetwork},
	}
	for _, r := range registrations {
		if err := v.RegisterValidation(r.tag, r.fn); err != nil {
			return nil, fmt.Errorf("validator: register %q: %w", r.tag, err)
		}
	}

	return &Validator{v: v}, nil
}

// Struct validates s and returns a domain validation error listing every
// violation, or nil when the value is valid.
//
// All violations are returned at once: making a user fix one field per round
// trip is a poor experience on a mobile form.
func (val *Validator) Struct(s any) error {
	err := val.v.Struct(s)
	if err == nil {
		return nil
	}

	var invalid *govalidator.InvalidValidationError
	if errors.As(err, &invalid) {
		// Programmer error: a non-struct was passed in.
		return domain.ErrInternal.WithCause(err)
	}

	var fieldErrors govalidator.ValidationErrors
	if !errors.As(err, &fieldErrors) {
		return domain.ErrInternal.WithCause(err)
	}

	violations := make([]domain.FieldViolation, 0, len(fieldErrors))
	for _, fe := range fieldErrors {
		violations = append(violations, domain.FieldViolation{
			Field:   fe.Field(),
			Rule:    fe.Tag(),
			Message: messageFor(fe),
		})
	}

	return domain.ErrValidation.WithViolations(violations...)
}

// messageFor renders a human-readable message for one failed rule.
func messageFor(fe govalidator.FieldError) string {
	field := fe.Field()
	switch fe.Tag() {
	case "required":
		return fmt.Sprintf("%s is required.", field)
	case "email":
		return "Enter a valid email address."
	case "min":
		if fe.Kind() == reflect.String {
			return fmt.Sprintf("%s must be at least %s characters.", field, fe.Param())
		}
		return fmt.Sprintf("%s must be at least %s.", field, fe.Param())
	case "max":
		if fe.Kind() == reflect.String {
			return fmt.Sprintf("%s must be at most %s characters.", field, fe.Param())
		}
		return fmt.Sprintf("%s must be at most %s.", field, fe.Param())
	case "len":
		return fmt.Sprintf("%s must be exactly %s characters.", field, fe.Param())
	case "oneof":
		return fmt.Sprintf("%s must be one of: %s.", field, strings.ReplaceAll(fe.Param(), " ", ", "))
	case "uuid", "uuid4":
		return fmt.Sprintf("%s must be a valid identifier.", field)
	case "eqfield":
		return fmt.Sprintf("%s must match %s.", field, fe.Param())
	case "strongpassword":
		return "Password must be at least 12 characters and include an upper-case letter, a lower-case letter and a digit."
	case "decimalpositive":
		return fmt.Sprintf("%s must be a number greater than zero.", field)
	case "decimalnonnegative":
		return fmt.Sprintf("%s must be a number of zero or more.", field)
	case "assetcode":
		return fmt.Sprintf("%s is not a supported asset.", field)
	case "network":
		return fmt.Sprintf("%s is not a supported network.", field)
	default:
		return fmt.Sprintf("%s is invalid.", field)
	}
}

// minPasswordLength follows the NIST SP 800-63B guidance that length is the
// dominant factor in password strength.
const minPasswordLength = 12

// validateStrongPassword enforces length plus basic character variety.
func validateStrongPassword(fl govalidator.FieldLevel) bool {
	password := fl.Field().String()
	if len([]rune(password)) < minPasswordLength {
		return false
	}

	var hasUpper, hasLower, hasDigit bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	return hasUpper && hasLower && hasDigit
}

// decimalFromField reads a decimal from either a decimal.Decimal field or its
// string representation, since request DTOs carry amounts as strings to avoid
// float rounding in JSON.
func decimalFromField(fl govalidator.FieldLevel) (decimal.Decimal, bool) {
	field := fl.Field()

	if field.Kind() == reflect.String {
		d, err := decimal.NewFromString(field.String())
		if err != nil {
			return decimal.Zero, false
		}
		return d, true
	}

	if d, ok := field.Interface().(decimal.Decimal); ok {
		return d, true
	}
	return decimal.Zero, false
}

// validateDecimalPositive accepts values strictly greater than zero.
func validateDecimalPositive(fl govalidator.FieldLevel) bool {
	d, ok := decimalFromField(fl)
	return ok && d.IsPositive()
}

// validateDecimalNonNegative accepts zero and positive values.
func validateDecimalNonNegative(fl govalidator.FieldLevel) bool {
	d, ok := decimalFromField(fl)
	return ok && !d.IsNegative()
}

// supportedAssets mirrors the seed rows in migration 000003.
var supportedAssets = map[string]struct{}{
	"USDC": {}, "USDT": {}, "EUR": {}, "USD": {}, "GBP": {},
}

func validateAssetCode(fl govalidator.FieldLevel) bool {
	_, ok := supportedAssets[strings.ToUpper(fl.Field().String())]
	return ok
}

// supportedNetworks mirrors the CHECK constraint in migration 000005.
var supportedNetworks = map[string]struct{}{
	"ethereum": {}, "polygon": {}, "arbitrum": {},
	"base": {}, "tron": {}, "solana": {},
}

func validateNetwork(fl govalidator.FieldLevel) bool {
	_, ok := supportedNetworks[strings.ToLower(fl.Field().String())]
	return ok
}
