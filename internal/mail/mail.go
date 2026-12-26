package mail

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// maxLineLength is the max. allowed numbers of characters per line an e-mail,
// *including* the terminating CRLF
// (https://datatracker.ietf.org/doc/html/rfc2822#section-3.5)
const maxLineLength = 1000

var (
	// ErrMalformed is returned when an email cannot be parsed well enough to
	// modify its headers, for example when it has no header/body separator.
	ErrMalformed = errors.New("malformed email")

	// ErrHeaderNotFound is returned when ReplaceHeader cannot find the header
	// that should be replaced.
	ErrHeaderNotFound = errors.New("header not found")

	// ErrInvalidHeader is returned when a header cannot be serialized.
	ErrInvalidHeader = errors.New("invalid header")
)

// Header represent a single header key-value.
// (Fields are named as in the RFC.)
type Header struct {
	Name string
	Body string
}

// AsHeader converts the header name and body to an email header line.
// The line is terminated with \r\n.
// If the header is invalid because it is too long or name or body contain
// an invalid characters an error is returned.
//
// https://datatracker.ietf.org/doc/html/rfc2822#section-2.2
func AsHeader(name, body string) ([]byte, error) {
	if !isValidHeaderName(name) {
		return nil, fmt.Errorf("%w: header name contains an invalid character", ErrInvalidHeader)
	}

	if !isValidHeaderBody(body) {
		return nil, fmt.Errorf("%w: header body contains an invalid character", ErrInvalidHeader)
	}

	hdr := make([]byte, 0, len(name)+len(body)+4)
	hdr = append(hdr, name...)
	hdr = append(hdr, ':', ' ')
	hdr = append(hdr, body...)
	hdr = append(hdr, '\r', '\n')
	if len(hdr) > maxLineLength {
		return nil, fmt.Errorf("%w: header is too long", ErrInvalidHeader)
	}

	return hdr, nil
}

// AsHeaders converts the map to an email header section
func AsHeaders(hdrs []*Header) ([]byte, error) {
	result := make([]byte, 0, 4096)

	for _, hdr := range hdrs {
		bHdr, err := AsHeader(hdr.Name, hdr.Body)
		if err != nil {
			return nil, fmt.Errorf("converting header '%q: %q' failed: %w",
				hdr.Name, hdr.Body, err)
		}

		result = append(result, bHdr...)
	}

	return result, nil
}

// AddHeaders inserts additional headers to the e-mail at [path].
// The file must be in RFC2822 format.
func AddHeaders(path string, headers []byte) error {
	tmpfileFd, err := createTempInSameDir(path)
	if err != nil {
		return err
	}

	emailFd, err := os.Open(path)
	if err != nil {
		_ = tmpfileFd.Close()
		_ = os.Remove(tmpfileFd.Name())
		return err
	}
	defer emailFd.Close()

	err = addHeaders(emailFd, tmpfileFd, headers)
	if err != nil {
		_ = tmpfileFd.Close()
		delErr := os.Remove(tmpfileFd.Name())
		return errors.Join(err, delErr)
	}

	if err := tmpfileFd.Close(); err != nil {
		delErr := os.Remove(tmpfileFd.Name())
		return errors.Join(
			fmt.Errorf("writing tempfile failed: %w", err),
			delErr,
		)
	}

	if err := os.Rename(tmpfileFd.Name(), path); err != nil {
		delErr := os.Remove(tmpfileFd.Name())
		return errors.Join(err, delErr)
	}

	return nil
}

// addHeaders reads an email from in, inserts the additional headers and writes
// the result to out.
func addHeaders(in io.Reader, out io.Writer, hdrs []byte) error {
	emailBr := bufio.NewReader(in)
	tmpfileBw := bufio.NewWriter(out)

	for {
		line, readErr := emailBr.ReadBytes('\n')
		if len(line) > 0 {
			if isBlankLine(line) {
				eol := lineEnding(line)
				if err := writeHeadersWithEOL(tmpfileBw, hdrs, eol); err != nil {
					return err
				}

				if _, err := tmpfileBw.Write(line); err != nil {
					return fmt.Errorf("writing failed: %w", err)
				}

				if _, err := io.Copy(tmpfileBw, emailBr); err != nil {
					return fmt.Errorf("copying email failed: %w", err)
				}

				if err := tmpfileBw.Flush(); err != nil {
					return fmt.Errorf("flushing buffer failed: %w", err)
				}

				return nil
			}

			if _, err := tmpfileBw.Write(line); err != nil {
				return fmt.Errorf("copying data failed: %w", err)
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return fmt.Errorf("%w: header end not found", ErrMalformed)
			}
			return fmt.Errorf("reading email failed: %w", readErr)
		}
	}
}

// ReplaceHeader replaces the first occurrence of a header in the e-mail at [path].
func ReplaceHeader(path string, hdr Header) error {
	tmpfileFd, err := createTempInSameDir(path)
	if err != nil {
		return err
	}

	emailFd, err := os.Open(path)
	if err != nil {
		_ = tmpfileFd.Close()
		_ = os.Remove(tmpfileFd.Name())
		return err
	}
	defer emailFd.Close()

	err = replaceHeader(emailFd, tmpfileFd, hdr)
	if err != nil {
		_ = tmpfileFd.Close()
		delErr := os.Remove(tmpfileFd.Name())
		return errors.Join(err, delErr)
	}

	if err := tmpfileFd.Close(); err != nil {
		delErr := os.Remove(tmpfileFd.Name())
		return errors.Join(
			fmt.Errorf("writing tempfile failed: %w", err),
			delErr,
		)
	}

	if err := os.Rename(tmpfileFd.Name(), path); err != nil {
		delErr := os.Remove(tmpfileFd.Name())
		return errors.Join(err, delErr)
	}

	return nil
}

// replaceHeader reads an email from in, replaces the first occurrence of the
// named header (with RFC5322 multiline folding support) and writes the result to out.
func replaceHeader(in io.Reader, out io.Writer, hdr Header) error {
	emailBr := bufio.NewReader(in)
	tmpfileBw := bufio.NewWriter(out)

	prefix := []byte(hdr.Name + ":")
	replaced := false
	skipContinuation := false // true when skipping FWS continuation lines of the old header

	for {
		line, readErr := emailBr.ReadBytes('\n')
		if len(line) > 0 {
			if isBlankLine(line) {
				if !replaced {
					return fmt.Errorf("%w: header %q not found", ErrHeaderNotFound, hdr.Name)
				}

				if _, err := tmpfileBw.Write(line); err != nil {
					return fmt.Errorf("writing failed: %w", err)
				}

				if _, err := io.Copy(tmpfileBw, emailBr); err != nil {
					return fmt.Errorf("copying email failed: %w", err)
				}

				if err := tmpfileBw.Flush(); err != nil {
					return fmt.Errorf("flushing buffer failed: %w", err)
				}

				return nil
			}

			skipLine := false
			if skipContinuation {
				if line[0] == ' ' || line[0] == '\t' {
					skipLine = true
				} else {
					skipContinuation = false
				}
			}

			if !skipLine {
				if !replaced && headerLineMatches(line, prefix) {
					eol := lineEnding(line)
					replacement := make([]byte, 0, len(hdr.Name)+len(hdr.Body)+4)
					replacement = append(replacement, hdr.Name...)
					replacement = append(replacement, ':', ' ')
					replacement = append(replacement, sanitizeHeaderValue(hdr.Body)...)
					replacement = append(replacement, eol...)

					if _, err := tmpfileBw.Write(replacement); err != nil {
						return fmt.Errorf("writing failed: %w", err)
					}

					replaced = true
					skipContinuation = true
				} else {
					if _, err := tmpfileBw.Write(line); err != nil {
						return fmt.Errorf("copying data failed: %w", err)
					}
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return fmt.Errorf("%w: header end not found", ErrMalformed)
			}
			return fmt.Errorf("reading email failed: %w", readErr)
		}
	}
}

func createTempInSameDir(path string) (*os.File, error) {
	return os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
}

func isBlankLine(line []byte) bool {
	return bytes.Equal(line, []byte("\r\n")) || bytes.Equal(line, []byte("\n"))
}

func lineEnding(line []byte) []byte {
	if bytes.HasSuffix(line, []byte("\r\n")) {
		return []byte("\r\n")
	}

	return []byte("\n")
}

func writeHeadersWithEOL(w io.Writer, hdrs, eol []byte) error {
	if len(hdrs) == 0 {
		return nil
	}

	if !bytes.Equal(eol, []byte("\r\n")) {
		hdrs = bytes.ReplaceAll(hdrs, []byte("\r\n"), eol)
	}

	if _, err := w.Write(hdrs); err != nil {
		return fmt.Errorf("writing failed: %w", err)
	}

	return nil
}

func headerLineMatches(line, prefix []byte) bool {
	if len(line) < len(prefix) {
		return false
	}

	return bytes.EqualFold(line[:len(prefix)], prefix)
}

func sanitizeHeaderValue(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func isValidHeaderName(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		if r < 33 || r > 126 || r == ':' {
			return false
		}
	}

	return true
}

func isValidHeaderBody(s string) bool {
	for _, r := range s {
		if r == ' ' || r == '\t' {
			continue
		}

		if r < 33 || r > 126 {
			return false
		}
	}

	return true
}
