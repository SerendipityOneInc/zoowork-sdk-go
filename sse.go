package zoowork

import (
	"bufio"
	"errors"
	"io"
	"iter"
	"strings"
)

// SSEMessage is one Server-Sent Events frame. The ID can contain an opaque resume token.
type SSEMessage struct {
	Event string
	ID    *string
	Data  any
}

// ParseSSE reads Server-Sent Events, including multiline data. It leaves reader ownership to the caller.
func ParseSSE(reader io.Reader) iter.Seq2[SSEMessage, error] {
	return func(yield func(SSEMessage, error) bool) {
		input := bufio.NewReader(reader)
		event := "message"
		var id *string
		var lines []string
		firstLine := true
		skipLF := false
		flush := func() bool {
			if len(lines) == 0 && event == "message" && id == nil {
				return true
			}
			raw := strings.Join(lines, "\n")
			var data any
			if err := decodeJSON([]byte(raw), &data); err != nil {
				data = raw
			}
			proceed := yield(SSEMessage{Event: event, ID: id, Data: data}, nil)
			event, id, lines = "message", nil, nil
			return proceed
		}
		for {
			line, err := readSSELine(input, &skipLF)
			if err == nil || line != "" {
				if firstLine {
					line = strings.TrimPrefix(line, "\ufeff")
					firstLine = false
				}
				if line == "" {
					if !flush() {
						return
					}
				} else if !strings.HasPrefix(line, ":") {
					field, value, _ := strings.Cut(line, ":")
					value = strings.TrimPrefix(value, " ")
					switch field {
					case "event":
						event = value
					case "id":
						if !strings.ContainsRune(value, '\x00') {
							id = &value
						}
					case "data":
						lines = append(lines, value)
					}
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					flush()
				} else {
					yield(SSEMessage{}, err)
				}
				return
			}
		}
	}
}

func readSSELine(reader *bufio.Reader, skipLF *bool) (string, error) {
	var line strings.Builder
	for {
		char, err := reader.ReadByte()
		if err != nil {
			return line.String(), err
		}
		if *skipLF {
			*skipLF = false
			if char == '\n' {
				continue
			}
		}
		if char == '\r' || char == '\n' {
			*skipLF = char == '\r'
			return line.String(), nil
		}
		line.WriteByte(char)
	}
}
