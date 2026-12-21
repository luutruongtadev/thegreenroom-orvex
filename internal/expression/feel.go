package expression

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var feelComparison = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z_0-9]*)\s*(>=|<=|!=|>|<|=)\s*(-?[0-9]+\b|true\b|false\b|"(?:[^"\\\x00-\x1f]|\\.)*")`)
var feelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*`)
var feelConnective = regexp.MustCompile(`^(and|or)\b`)

// Translate only the typed FEEL subset. CEL handles grouping and evaluation
// after every operand and connective has been recognized.
func translateFEEL(source string, schema map[string]string) (string, error) {
	fail := fmt.Errorf("unsupported FEEL: expected typed comparisons or boolean operands joined by and/or")
	if len(source) > 4096 {
		return "", fail
	}
	rest := strings.TrimSpace(strings.TrimPrefix(source, "="))
	var tokens []string
	operand, depth := true, 0
	for rest != "" {
		var consumed string
		switch {
		case operand && rest[0] == '(':
			consumed = "("
			tokens = append(tokens, consumed)
			depth++
		case !operand && depth > 0 && rest[0] == ')':
			consumed = ")"
			tokens = append(tokens, consumed)
			depth--
		case operand:
			if m := feelComparison.FindStringSubmatch(rest); m != nil {
				consumed = m[0]
				name, op, literal := m[1], m[2], m[3]
				kind := "int"
				switch {
				case literal[0] == '"':
					kind = "string"
					var value string
					if err := json.Unmarshal([]byte(literal), &value); err != nil {
						return "", fail
					}
					quoted, _ := json.Marshal(value)
					literal = string(quoted)
				case literal == "true" || literal == "false":
					kind = "bool"
				}
				if schema[name] != kind || name == "true" || name == "false" ||
					kind != "int" && op != "=" && op != "!=" {
					return "", fail
				}
				if op == "=" {
					op = "=="
				}
				tokens = append(tokens, name, op, literal)
			} else {
				consumed = feelName.FindString(rest)
				if schema[consumed] != "bool" && consumed != "true" && consumed != "false" {
					return "", fail
				}
				tokens = append(tokens, consumed)
			}
			operand = false
		default:
			consumed = feelConnective.FindString(rest)
			if consumed == "" {
				return "", fail
			}
			if consumed == "and" {
				tokens = append(tokens, "&&")
			} else {
				tokens = append(tokens, "||")
			}
			operand = true
		}
		if consumed == "" {
			return "", fail
		}
		rest = strings.TrimSpace(rest[len(consumed):])
	}
	if operand || depth != 0 {
		return "", fail
	}
	return strings.Join(tokens, " "), nil
}
