// Package forge holds everything about forges: requests to their API, the Forgejo that takes the pull requests, and
// GitHub, where pull requests of others come from.
package forge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// WorkflowFolders hold what the forges run on the owner's runners: GitHub's, and Forgejo's.
var WorkflowFolders = []string{".github/workflows/", ".forgejo/workflows/"}

// requestTimeout is how long one request may take.
const requestTimeout = 30 * time.Second

// userAgent names cortex, which GitHub requires of every request.
const userAgent = "cortex"

// client is the address of an API and the headers every request to it carries.
type client struct {
	base    string
	headers map[string]string
}

// StatusError is an answer of the API other than a success.
type StatusError struct {
	Method, Path string
	Status       int
	Message      string
}

func (e *StatusError) Error() string {
	text := fmt.Sprintf("%s %s returned %d", e.Method, e.Path, e.Status)
	if e.Message != "" {
		text += ": " + e.Message
	}
	return text
}

// request sends body as JSON, if there is one, and reads the answer into into, if it is set.
func request(c client, method, path string, body, into any) error {
	var content io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		content = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, strings.TrimSuffix(c.base, "/")+path, content)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range c.headers {
		req.Header.Set(name, value)
	}
	answer, err := (&http.Client{Timeout: requestTimeout}).Do(req)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		return err
	}
	if answer.StatusCode < 200 || answer.StatusCode > 299 {
		var message struct {
			Message string `json:"message"`
		}
		json.Unmarshal(text, &message)
		return &StatusError{Method: method, Path: path, Status: answer.StatusCode, Message: message.Message}
	}
	if into == nil || len(bytes.TrimSpace(text)) == 0 {
		return nil
	}
	return json.Unmarshal(text, into)
}
