package treenode

import (
	"fmt"
	"math"
	"strings"
)

const (
	STEP_LEN = 3
	ALPHABET = "0123456789"
)

func (c pathConfig) BuildPathPart(numPreviousAncestors int64) string {
	return c.buildPathPart(numPreviousAncestors)
}
func (c pathConfig) AncestorPath(path string, numAncestors int64) (string, error) {
	return c.ancestorPath(path, numAncestors)
}
func (c pathConfig) LastPathNumber(path string) (int64, error) { return c.lastPathNumber(path) }

func (c pathConfig) buildPathPart(numPreviousAncestors int64) string {
	if numPreviousAncestors < 0 {
		panic(ErrTooLittleAncestors)
	}

	if numPreviousAncestors >= c.maxPathNumber {
		panic(fmt.Errorf("numPreviousAncestors must be less than %d: %w", c.maxPathNumber, ErrTooManyAncestors))
	}

	numPreviousAncestors++

	var base = int64(len(c.Alphabet))
	var pathParts = make([]byte, c.StepLen)
	for i := c.StepLen - 1; i >= 0; i-- {
		pathParts[i] = c.Alphabet[numPreviousAncestors%base]
		numPreviousAncestors /= base
	}

	return string(pathParts)
}

func (c pathConfig) ancestorPath(path string, numAncestors int64) (string, error) {
	if numAncestors < 0 {
		return "", ErrTooLittleAncestors
	}

	if len(path)%c.StepLen != 0 {
		return "", ErrInvalidPathLength
	}

	if numAncestors == 0 {
		return path, nil
	}

	if numAncestors > int64(len(path)/c.StepLen) {
		return "", ErrTooManyAncestors
	}

	return path[:len(path)-int(numAncestors)*c.StepLen], nil
}

func (c pathConfig) lastPathNumber(path string) (int64, error) {
	if len(path) < c.StepLen || len(path)%c.StepLen != 0 {
		return 0, ErrInvalidPathLength
	}

	var base = int64(len(c.Alphabet))
	var number int64
	for i := len(path) - c.StepLen; i < len(path); i++ {
		var digit = strings.IndexByte(c.Alphabet, path[i])
		if digit < 0 {
			return 0, fmt.Errorf("invalid digit %q in tree path %q", path[i], path)
		}
		number = number*base + int64(digit)
	}
	return number, nil
}

// PathConfig defines the encoding used for a model's materialized paths.
// A model can return it from TreePathConfig. Use the same configuration for
// every instance of the model. Zero fields use the default alphabet and width.
//
// The alphabet must contain at least two distinct ASCII digits or letters in
// ascending order, with letters all in the same case. This keeps path ordering
// compatible with the database and avoids reserved characters in prefix queries.
type PathConfig struct {
	Alphabet string
	StepLen  int
}

type pathConfig struct {
	PathConfig
	maxPathNumber int64
}

func TreePathConfig(model Model) pathConfig {
	var config PathConfig
	if model, ok := model.(interface{ TreePathConfig() PathConfig }); ok {
		config = model.TreePathConfig()
	}
	if config.Alphabet == "" {
		config.Alphabet = ALPHABET
	}
	if config.StepLen == 0 {
		config.StepLen = STEP_LEN
	}
	if len(config.Alphabet) < 2 || config.StepLen < 1 {
		panic(ErrInvalidPathConfig)
	}

	var previous byte
	var upper, lower bool
	for i := 0; i < len(config.Alphabet); i++ {
		var digit = config.Alphabet[i]
		switch {
		case digit <= previous:
			panic(ErrInvalidPathConfig)
		case digit >= '0' && digit <= '9':
		case digit >= 'A' && digit <= 'Z':
			upper = true
		case digit >= 'a' && digit <= 'z':
			lower = true
		default:
			panic(ErrInvalidPathConfig)
		}
		previous = digit
	}
	if upper && lower {
		panic(ErrInvalidPathConfig)
	}

	var base = int64(len(config.Alphabet))
	var maxPathNumber int64
	for i := 0; i < config.StepLen; i++ {
		if maxPathNumber > (math.MaxInt64-(base-1))/base {
			panic(ErrInvalidPathConfig)
		}
		maxPathNumber = maxPathNumber*base + (base - 1)
	}
	return pathConfig{PathConfig: config, maxPathNumber: maxPathNumber}
}
