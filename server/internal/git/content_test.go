package git

import (
	"strings"
	"testing"
)

func TestCappedReadKeepsAFileAtTheLimitAndRefusesOneByteMore(t *testing.T) {
	content, fits, err := readCapped(strings.NewReader("12345"), 5)
	check(t, err)
	isTrue(t, fits && string(content) == "12345", content)
	content, fits, err = readCapped(strings.NewReader("12345"), 4)
	check(t, err)
	isTrue(t, !fits && content == nil, content)
}
