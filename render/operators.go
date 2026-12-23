package render

import (
	"fmt"
	"math"
	"strings"

	"github.com/kashifkhan0771/joseki/limits"
	"github.com/kashifkhan0771/joseki/value"
)

// applyOperator works out left operator right, for every operator
// except "and" and "or", which evaluateBinary handles itself.
func applyOperator(operator string, left, right any, sandbox *limits.Sandbox) (any, error) {
	switch operator {
	case "==":
		return value.Equal(left, right), nil
	case "!=":
		return !value.Equal(left, right), nil

	case "<", ">", "<=", ">=":
		order, err := value.Compare(left, right)
		if err != nil {
			return nil, err
		}
		switch operator {
		case "<":
			return order < 0, nil
		case ">":
			return order > 0, nil
		case "<=":
			return order <= 0, nil
		}
		return order >= 0, nil

	case "in":
		return value.Contains(right, left)
	case "not in":
		found, err := value.Contains(right, left)
		return !found, err

	case "~":
		return joinText(left, right), nil
	}
	return calculate(operator, left, right, sandbox)
}

// joinText puts two values together as text. If one of them is safe HTML,
// the other is escaped, so the result is safe HTML too.
func joinText(left, right any) any {
	if value.IsSafe(left) || value.IsSafe(right) {
		return value.Escape(left) + value.Escape(right)
	}
	return value.ToString(left) + value.ToString(right)
}

// calculate does + - * / // % ** on two values.
//
// Two whole numbers give a whole number, except "/" which always gives a float,
// the same as Jinja. "+" also joins two strings or two lists,
// and "*" repeats a string: "ab" * 2 is "abab".
func calculate(operator string, left, right any, sandbox *limits.Sandbox) (any, error) {
	if result, done, err := joinOrRepeat(operator, left, right, sandbox); done {
		return result, err
	}

	leftInteger, leftIsInteger := value.Integer(left)
	rightInteger, rightIsInteger := value.Integer(right)
	if leftIsInteger && rightIsInteger && operator != "/" {
		return integerMath(operator, leftInteger, rightInteger)
	}

	leftNumber, leftIsNumber := value.Float(left)
	rightNumber, rightIsNumber := value.Float(right)
	if !leftIsNumber || !rightIsNumber {
		return nil, fmt.Errorf("can't use %s on %s and %s", operator, value.TypeName(left), value.TypeName(right))
	}
	return floatMath(operator, leftNumber, rightNumber)
}

// joinOrRepeat handles the string and list cases of + and *.
// done is false when the values are not strings or lists.
func joinOrRepeat(operator string, left, right any, sandbox *limits.Sandbox) (result any, done bool, err error) {
	leftText, leftIsText := value.String(left)
	rightText, rightIsText := value.String(right)

	switch operator {
	case "+":
		if leftIsText && rightIsText {
			return joinText(left, right), true, nil
		}
		if value.IsList(left) && value.IsList(right) {
			leftItems, _ := value.List(left)
			rightItems, _ := value.List(right)
			return append(append([]any{}, leftItems...), rightItems...), true, nil
		}

	case "*":
		if count, ok := value.Integer(right); ok && leftIsText {
			result, err := repeat(leftText, count, sandbox)
			return result, true, err
		}
		if count, ok := value.Integer(left); ok && rightIsText {
			result, err := repeat(rightText, count, sandbox)
			return result, true, err
		}
	}
	return nil, false, nil
}

// repeat repeats text count times. A count below 1 gives empty text.
// strings.Repeat panics when the result is too big to exist,
// so we check the size first and return an error instead.
func repeat(text string, count int64, sandbox *limits.Sandbox) (string, error) {
	if count <= 0 || text == "" {
		return "", nil
	}
	if count > int64(math.MaxInt/len(text)) {
		return "", fmt.Errorf("repeated string would be too long")
	}
	if err := sandbox.CheckSize(len(text) * int(count)); err != nil {
		return "", err
	}
	return strings.Repeat(text, int(count)), nil
}

// integerMath does math on two whole numbers.
// // and % round down like Jinja (and Python), so -7 // 2 is -4 and -7 % 2 is 1.
func integerMath(operator string, left, right int64) (any, error) {
	switch operator {
	case "+":
		return left + right, nil
	case "-":
		return left - right, nil
	case "*":
		return left * right, nil

	case "//":
		if right == 0 {
			return nil, fmt.Errorf("can't divide by zero")
		}
		result := left / right
		if left%right != 0 && (left < 0) != (right < 0) {
			result--
		}
		return result, nil

	case "%":
		if right == 0 {
			return nil, fmt.Errorf("can't divide by zero")
		}
		result := left % right
		if result != 0 && (result < 0) != (right < 0) {
			result += right
		}
		return result, nil

	case "**":
		// a negative power gives a fraction, so use floats for that
		if right < 0 {
			return math.Pow(float64(left), float64(right)), nil
		}
		// multiply by squaring, so even big powers take only a few steps
		result, base := int64(1), left
		for power := right; power > 0; power /= 2 {
			if power%2 == 1 {
				result *= base
			}
			base *= base
		}
		return result, nil
	}
	return nil, fmt.Errorf("unknown operator %s", operator)
}

// floatMath does math when at least one number is a float, or for "/".
func floatMath(operator string, left, right float64) (any, error) {
	switch operator {
	case "+":
		return left + right, nil
	case "-":
		return left - right, nil
	case "*":
		return left * right, nil
	case "**":
		return math.Pow(left, right), nil
	}

	// the rest divide, so check for zero first
	if right == 0 {
		return nil, fmt.Errorf("can't divide by zero")
	}
	switch operator {
	case "/":
		return left / right, nil
	case "//":
		return math.Floor(left / right), nil
	case "%":
		result := math.Mod(left, right)
		if result != 0 && (result < 0) != (right < 0) {
			result += right
		}
		return result, nil
	}
	return nil, fmt.Errorf("unknown operator %s", operator)
}
