package mail

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fho/rspamd-iscan/internal/testutils/mail"
)

func AssertNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func AssertErr(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error but got none")
	}
}

func TestAddHeaders(t *testing.T) {
	const expected = "From: someone@example.com\r\nTo: someone_else@example.com\r\nSubject: An RFC 822 formatted message\r\nNew-Header1: v1\r\nNew-Header2: v2\r\n\r\nThis is the plain text body of the message. Note the blank line\r\nbetween the header information and the body of the message.\r\n"

	tmpdir := t.TempDir()
	fd, err := os.CreateTemp(tmpdir, t.Name())
	AssertNoErr(t, err)

	exampleFd, err := os.Open(mail.TestHamMailPath(t))
	AssertNoErr(t, err)

	_, err = io.Copy(fd, exampleFd)
	AssertNoErr(t, err)

	err = fd.Close()
	AssertNoErr(t, err)
	_ = exampleFd.Close()

	hdrs, err := AsHeaders([]*Header{
		{Name: "New-Header1", Body: "v1"},
		{Name: "New-Header2", Body: "v2"},
	})
	AssertNoErr(t, err)
	err = AddHeaders(fd.Name(), hdrs)
	AssertNoErr(t, err)

	result, err := os.ReadFile(fd.Name())
	AssertNoErr(t, err)

	if !bytes.Equal(result, []byte(expected)) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), expected)
	}
}

func writeTempMail(t *testing.T, content []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "mail.eml")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestAsHeader_AllowsSpacesInBody(t *testing.T) {
	hdr, err := AsHeader("X-Test", "hello world")
	AssertNoErr(t, err)

	expected := []byte("X-Test: hello world\r\n")
	if !bytes.Equal(hdr, expected) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(hdr), string(expected))
	}
}

func TestAddHeaders_SeparatorAcrossReadBoundary(t *testing.T) {
	longValue := strings.Repeat("a", 4086)
	input := "X-Long: " + longValue + "\r\n\r\nbody\r\n"
	expected := "X-Long: " + longValue + "\r\nNew-Header: v1\r\n\r\nbody\r\n"

	path := writeTempMail(t, []byte(input))
	hdrs, err := AsHeaders([]*Header{{Name: "New-Header", Body: "v1"}})
	AssertNoErr(t, err)

	AssertNoErr(t, AddHeaders(path, hdrs))

	result, err := os.ReadFile(path)
	AssertNoErr(t, err)

	if !bytes.Equal(result, []byte(expected)) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), expected)
	}
}

func TestAddHeaders_LFOnlyMessage(t *testing.T) {
	input := "From: someone@example.com\nSubject: test\n\nbody\n"
	expected := "From: someone@example.com\nSubject: test\nNew-Header: v1\n\nbody\n"

	path := writeTempMail(t, []byte(input))
	hdrs, err := AsHeaders([]*Header{{Name: "New-Header", Body: "v1"}})
	AssertNoErr(t, err)

	AssertNoErr(t, AddHeaders(path, hdrs))

	result, err := os.ReadFile(path)
	AssertNoErr(t, err)

	if !bytes.Equal(result, []byte(expected)) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), expected)
	}
}

func TestAddHeaders_PreservesBinaryBody(t *testing.T) {
	body := []byte{0x00, 0x01, 0xff, '\n', '\r', '\n', 'b', 'o', 'd', 'y'}
	input := append([]byte("Subject: test\r\n\r\n"), body...)
	expected := append([]byte("Subject: test\r\nNew-Header: v1\r\n\r\n"), body...)

	path := writeTempMail(t, input)
	hdrs, err := AsHeaders([]*Header{{Name: "New-Header", Body: "v1"}})
	AssertNoErr(t, err)

	AssertNoErr(t, AddHeaders(path, hdrs))

	result, err := os.ReadFile(path)
	AssertNoErr(t, err)

	if !bytes.Equal(result, expected) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), string(expected))
	}
}

func TestAddHeaders_MalformedMessage(t *testing.T) {
	hdrs, err := AsHeaders([]*Header{{Name: "New-Header", Body: "v1"}})
	AssertNoErr(t, err)

	for _, input := range [][]byte{
		{},
		[]byte("Subject: no separator\r\n"),
	} {
		path := writeTempMail(t, input)
		err = AddHeaders(path, hdrs)
		if !errors.Is(err, ErrMalformed) {
			t.Fatalf("expected ErrMalformed for %q, got %v", input, err)
		}
	}
}

func TestReplaceHeader_LongLinePreservesBody(t *testing.T) {
	longValue := strings.Repeat("b", 20000)
	body := []byte("line1\nline2\r\n\x00binary\xff\n")
	input := append([]byte("Subject: old\r\nX-Long: "+longValue+"\r\n\r\n"), body...)
	expected := append([]byte("Subject: new\r\nX-Long: "+longValue+"\r\n\r\n"), body...)

	path := writeTempMail(t, input)
	AssertNoErr(t, ReplaceHeader(path, Header{Name: "Subject", Body: "new"}))

	result, err := os.ReadFile(path)
	AssertNoErr(t, err)

	if !bytes.Equal(result, expected) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), string(expected))
	}
}

func TestReplaceHeader_LFOnlyMessage(t *testing.T) {
	input := "Subject: old\nFrom: someone@example.com\n\nbody\n"
	expected := "Subject: new\nFrom: someone@example.com\n\nbody\n"

	path := writeTempMail(t, []byte(input))
	AssertNoErr(t, ReplaceHeader(path, Header{Name: "Subject", Body: "new"}))

	result, err := os.ReadFile(path)
	AssertNoErr(t, err)

	if !bytes.Equal(result, []byte(expected)) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), expected)
	}
}

func TestReplaceHeader_FoldedHeader(t *testing.T) {
	input := "Subject: old\r\n continuation\r\nFrom: someone@example.com\r\n\r\nbody\r\n"
	expected := "Subject: new\r\nFrom: someone@example.com\r\n\r\nbody\r\n"

	path := writeTempMail(t, []byte(input))
	AssertNoErr(t, ReplaceHeader(path, Header{Name: "Subject", Body: "new"}))

	result, err := os.ReadFile(path)
	AssertNoErr(t, err)

	if !bytes.Equal(result, []byte(expected)) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), expected)
	}
}

func TestReplaceHeader_MissingHeader(t *testing.T) {
	path := writeTempMail(t, []byte("From: someone@example.com\r\n\r\nbody\r\n"))

	err := ReplaceHeader(path, Header{Name: "Subject", Body: "new"})
	if !errors.Is(err, ErrHeaderNotFound) {
		t.Fatalf("expected ErrHeaderNotFound, got %v", err)
	}
}

func TestReplaceHeader_MalformedMessage(t *testing.T) {
	path := writeTempMail(t, []byte("Subject: old\r\n"))

	err := ReplaceHeader(path, Header{Name: "Subject", Body: "new"})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("expected ErrMalformed, got %v", err)
	}
}

func TestReplaceHeader(t *testing.T) {
	const expected = "From: newperson@example.com\r\nTo: someone_else@example.com\r\nSubject: An RFC 822 formatted message\r\n\r\nThis is the plain text body of the message. Note the blank line\r\nbetween the header information and the body of the message.\r\n"

	tmpdir := t.TempDir()
	fd, err := os.CreateTemp(tmpdir, t.Name())
	AssertNoErr(t, err)

	exampleFd, err := os.Open(mail.TestHamMailPath(t))
	AssertNoErr(t, err)

	_, err = io.Copy(fd, exampleFd)
	AssertNoErr(t, err)

	err = fd.Close()
	AssertNoErr(t, err)
	_ = exampleFd.Close()

	// Replace the From header
	err = ReplaceHeader(fd.Name(), Header{
		Name: "From",
		Body: "newperson@example.com",
	})
	AssertNoErr(t, err)

	result, err := os.ReadFile(fd.Name())
	AssertNoErr(t, err)

	if !bytes.Equal(result, []byte(expected)) {
		t.Errorf("Got:\n%q\nExpected:\n%q\n", string(result), expected)
	}
}
