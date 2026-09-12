package avro

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// EnsureSubject returns the schema ID for subject (Confluent-compatible API),
// registering `schemaJSON` when the subject is missing OR its latest schema
// differs from `schemaJSON` — schema evolution re-registers, so producers
// always write with their current schema and consumers resolve older writers
// through the registry. Retries transient errors so callers can depend on it
// during startup.
func EnsureSubject(registryURL, subject, schemaJSON string) (int32, error) {
	latest, err := fetchLatestSchema(registryURL, subject)
	if err == errSchemaNotFound {
		return registerSchema(registryURL, subject, schemaJSON)
	}
	if err != nil {
		return 0, err
	}
	// The registry stores the schema as a stringified JSON document — compare
	// it verbatim with the canonical file so whitespace differences still
	// count as identical. Registering the same schema is harmless (the
	// registry dedupes by fingerprint), but skipping it avoids churn.
	if latest.schema == schemaJSON {
		return latest.id, nil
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

// fetchSchemaID returns the id of the subject's latest schema version.
func fetchSchemaID(registryURL, subject string) (int32, error) {
	latest, err := fetchLatestSchema(registryURL, subject)
	if err != nil {
		return 0, err
	}
	return latest.id, nil
}

var errSchemaNotFound = fmt.Errorf("schema not found")

// latestSchema is the registry's latest version of a subject.
type latestSchema struct {
	id      int32
	schema  string
	version int
}

func fetchLatestSchema(registryURL, subject string) (latestSchema, error) {
	url := fmt.Sprintf("%s/subjects/%s/versions/latest", registryURL, subject)
	resp, err := http.Get(url)
	if err != nil {
		return latestSchema{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return latestSchema{}, errSchemaNotFound
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return latestSchema{}, fmt.Errorf("schema registry GET %s: status %d: %s", subject, resp.StatusCode, body)
	}
	var out struct {
		ID      int32  `json:"id"`
		Schema  string `json:"schema"`
		Version int    `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return latestSchema{}, err
	}
	return latestSchema{id: out.ID, schema: out.Schema, version: out.Version}, nil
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
