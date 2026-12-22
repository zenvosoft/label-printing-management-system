package gs1

import "fmt"

// Digit patterns of EAN symbols as widths of space, bar, space, bar. Set L is
// used on the left, set G is L read backwards, set R has the colours changed.
var eanDigits = [10]string{"3211", "2221", "2122", "1411", "1132", "1231", "1114", "1312", "1213", "3112"}

// eanParity says for each first digit which of the six left digits use set G.
var eanParity = [10]string{"LLLLLL", "LLGLGG", "LLGGLG", "LLGGGL", "LGLLGG", "LGGLLG", "LGGGLL", "LGLGLG", "LGLGGL", "LGGLGL"}

// EAN13 returns the element widths of an EAN-13 symbol, starting with a bar.
// A GTIN-12 is written with a leading zero.
func EAN13(code string) ([]int, error) {
	if len(code) == 14 && code[0] == '0' {
		code = code[1:]
	}
	if len(code) == 12 {
		code = "0" + code
	}
	if len(code) != 13 || !Digits(code) {
		return nil, fmt.Errorf("an EAN-13 barcode needs a GTIN with 13 digits")
	}
	if !checked(code) {
		return nil, fmt.Errorf("the check digit is wrong: %c was expected", CheckDigit(code[:12]))
	}
	out := []int{1, 1, 1}
	parity := eanParity[code[0]-'0']
	for i := 1; i <= 6; i++ {
		p := eanDigits[code[i]-'0']
		for j := range p {
			if parity[i-1] == 'G' {
				j = 3 - j
			}
			out = append(out, int(p[j]-'0'))
		}
	}
	out = append(out, 1, 1, 1, 1, 1)
	for i := 7; i <= 12; i++ {
		for _, w := range eanDigits[code[i]-'0'] {
			out = append(out, int(w-'0'))
		}
	}
	return append(out, 1, 1, 1), nil
}
