// Package mask implements the display masking rule from SPEC section 6.
package mask

// Stars is the fixed mask suffix.
const Stars = "********"

// MinPartial is the shortest value that shows its first 4 characters.
const MinPartial = 12

// Value masks a sensitive value: the first 4 characters then "********";
// values shorter than 12 characters are fully masked.
func Value(v string) string {
	r := []rune(v)
	if len(r) < MinPartial {
		return Stars
	}
	return string(r[:4]) + Stars
}

// Display returns what a client should show for an item value.
// Non-sensitive values and values with security off are shown as-is.
func Display(v string, sensitive, securityOff bool) string {
	if !sensitive || securityOff {
		return v
	}
	return Value(v)
}
