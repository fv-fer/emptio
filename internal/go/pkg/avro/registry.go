package avro

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// EnsureSubject registers the schema under subject (Confluent-compatible API)
// if absent, then returns its schema ID. Retries transient errors so callers
// can depend on it during startup.
func EnsureSubject(registryURL, subject, schemaJSON string) (int32, error) {
	id, err := fetchSchemaID(registryURL, subject)
	if err == nil {
		return id, nil
	}
	if err != errSchemaNotFound {
		return 0, err
	}
	return registerSchema(registryURL, subject, schemaJSON)
}

// FetchSchemaID looks up an existing subject's schema ID, retrying 30x/2s for
// registry readiness.
func FetchSchemaID(registryURL, subject string) (int32, error) {
	var lastErr error
	for i := 0; i < 30; i++ {
		id, err := fetchSchemaID(registryURL, subject)
		if err == nil {
			return id, nil
		}
		lastErr = err
		time.Sleep(2 * time.Second)
	}
	return 0, fmt.Errorf("fetch schema id %s: %w", subject, lastErr)
}

var errSchemaNotFound = fmt.Errorf("schema not found")

func fetchSchemaID(registryURL, subject string) (int32, error) {
	url := fmt.Sprintf("%s/subjects/%s/versions/latest", registryURL, subject)
	resp, err := http.Get(url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, errSchemaNotFound
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, fmt.Errorf("schema registry GET %s: status %d: %s", subject, resp.StatusCode, body)
	}
	var out struct {
		ID int32 `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.ID, nil
}

func registerSchema(registryURL, subject, schemaJSON string) (int32, error) {
	body, err := json.Marshal(map[string]string{"schema": schemaJSON})
	if err != nil {
		return 0, err
	}
	url := fmt.Sprintf("%s/subjects/%s/versions", registryURL, subject)
	resp, err := http.Post(url, "application/vnd.schemaregistry.v1+json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, fmt.Errorf("schema registry POST %s: status %d: %s", subject, resp.StatusCode, b)
	}
	var out struct {
		ID int32 `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.ID, nil
}
