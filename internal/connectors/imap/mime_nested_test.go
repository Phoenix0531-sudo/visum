package imap

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"
)

func parseNestedMailBody(t *testing.T, raw string) string {
	t.Helper()
	msg, err := ParseMessage("item-nested", []byte(raw), nil, nil, "", time.Time{})
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	return msg.Body
}

func TestMultipartRecursionLimit(t *testing.T) {
	for _, tc := range []struct {
		depth int
		want  string
	}{
		{32, "Nested leaf\n\nOuter sibling"},
		{33, "Outer sibling"},
	} {
		t.Run(strconv.Itoa(tc.depth), func(t *testing.T) {
			part := "Content-Type: text/plain\r\n\r\nNested leaf"
			for level := 1; level <= tc.depth; level++ {
				boundary := "layer-" + strconv.Itoa(level)
				if level == tc.depth {
					part += "\r\n--" + boundary + "\r\nContent-Type: text/plain\r\n\r\nOuter sibling"
				}
				part = "Content-Type: multipart/mixed; boundary=" + boundary + "\r\n\r\n--" + boundary + "\r\n" + part + "\r\n--" + boundary + "--"
			}
			if got := parseNestedMailBody(t, part+"\r\n"); got != tc.want {
				t.Errorf("body at depth %d = %q, want %q", tc.depth, got, tc.want)
			}
		})
	}
}

func TestInlineEmbeddedMail(t *testing.T) {
	const embedded = "Subject: Forwarded note\r\nContent-Type: text/html\r\n\r\n<p>Forwarded body</p>"
	for _, tc := range []struct {
		name    string
		subtype string
		headers string
		payload string
	}{
		{"explicit inline", "mixed", "Content-Type: message/rfc822\r\nContent-Disposition: inline\r\n", embedded},
		{"digest default", "digest", "", embedded},
		{"encoded inline", "mixed", "Content-Type: message/rfc822\r\nContent-Transfer-Encoding: base64\r\n", base64.StdEncoding.EncodeToString([]byte(embedded))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "Content-Type: multipart/" + tc.subtype + "; boundary=outer\r\n\r\n" +
				"--outer\r\n" + tc.headers + "\r\n" + tc.payload + "\r\n--outer--\r\n"
			if got := parseNestedMailBody(t, raw); got != "Forwarded body" {
				t.Errorf("body = %q, want forwarded HTML as text", got)
			}
		})
	}
}

func TestMalformedEmbeddedMailKeepsOuterBody(t *testing.T) {
	raw := "Content-Type: multipart/mixed; boundary=outer\r\n\r\n" +
		"--outer\r\nContent-Type: message/rfc822\r\n\r\nInvalid header line\r\n\r\nBroken body\r\n" +
		"--outer\r\nContent-Type: text/plain\r\n\r\nOuter body\r\n--outer--\r\n"
	if got := parseNestedMailBody(t, raw); got != "Outer body" {
		t.Errorf("body = %q, want outer body only", got)
	}
}

func TestInlineForwardedAttachmentDepth(t *testing.T) {
	const forward = "Content-Type: message/rfc822\r\nContent-Disposition: inline\r\n\r\n"
	const embedded = "Content-Type: multipart/mixed; boundary=inner\r\n\r\n" +
		"--inner\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=note.txt\r\n\r\n" +
		"Enclosed note\r\n--inner--\r\n"
	for _, depth := range []int{2, 32, 33} {
		t.Run(strconv.Itoa(depth), func(t *testing.T) {
			raw := strings.Repeat(forward, depth-1) + embedded
			files, payloads, err := ExtractAttachments([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			if depth == 33 {
				if len(files) != 0 || len(payloads) != 0 {
					t.Error("extracted attachment beyond depth limit")
				}
				return
			}
			if len(files) != 1 || files[0].Name != "note.txt" || string(payloads[files[0].ID]) != "Enclosed note" {
				t.Errorf("unexpected forwarded attachment: files=%+v payloads=%q", files, payloads)
			}
		})
	}
}

func TestAttachedEmbeddedMailKeepsPayload(t *testing.T) {
	const embedded = "Subject: Enclosed note\r\n\r\nEnclosed body"
	raw := "Content-Type: multipart/mixed; boundary=outer\r\n\r\n" +
		"--outer\r\nContent-Type: text/plain\r\n\r\nOuter body\r\n" +
		"--outer\r\nContent-Type: message/rfc822\r\nContent-Disposition: attachment; filename=note.eml\r\n\r\n" +
		embedded + "\r\n--outer--\r\n"
	if got := parseNestedMailBody(t, raw); got != "Outer body" {
		t.Errorf("body = %q, want outer body only", got)
	}
	files, payloads, err := ExtractAttachments([]byte(raw))
	if err != nil || len(files) != 1 {
		t.Fatalf("ExtractAttachments: files=%+v err=%v", files, err)
	}
	file := files[0]
	if file.Name != "note.eml" || file.Type != "message/rfc822" || string(payloads[file.ID]) != embedded {
		t.Errorf("unexpected attached message: file=%+v payload=%q", file, payloads[file.ID])
	}
}
