// Package forge talks to the Forgejo that takes the pull requests, and to GitHub, where others open theirs.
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

var WorkflowFolders = []string{".github/workflows/", ".forgejo/workflows/"}

const requestTimeout = 30 * time.Second

// GitHub requires one of every request
const userAgent = "cortex"

type client struct {
	base    string
	headers map[string]string
}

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
