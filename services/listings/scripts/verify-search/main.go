// Command verify-search checks that the search index still mirrors the listings
// table, by counting.
//
// The projection is deliberately shaped so that this check is possible: the
// index keeps exactly ONE document per listing that is not `removed` — a paused,
// expired or suspended listing is hidden by a filter, not deleted (D6). So for
// every root category the number of index documents must equal the number of
// non-removed listings in that category's subtree. Fewer documents than rows
// means a publish was lost or a delete was too eager; more means documents for
// listings that no longer exist.
//
// This is the reconciliation layer under the two that keep expiry honest: the
// deadline decides visibility at query time (always right, even with every
// worker down), the sweeper makes the stored status agree, and this says out
// loud when the index has drifted.
//
// Run via `make verify-search` (requires `make up`). Exit code 1 on a mismatch,
// so it can gate a release.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/repository"
)

// indexPrefix mirrors the search consumer's per-category index naming
// (listings_<root category id>). It is duplicated rather than imported: the
// consumer lives in another service, and this tool's whole job is to check that
// the two agree.
const indexPrefix = "listings_"

func main() {
	dsn := flag.String("dsn", envOr("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/listings?sslmode=disable"), "postgres DSN")
	meili := flag.String("meili", envOr("MEILI_URL", "http://localhost:7700"), "Meilisearch URL")
	apiKey := flag.String("meili-api-key", envOr("MEILI_API_KEY", "emptio"), "Meilisearch API key")
	flag.Parse()

	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, *dsn)
	if err != nil {
		log.Fatalf("repository: %v", err)
	}
	defer repo.Close()

	counts, err := repo.DocCounts(ctx)
	if err != nil {
		log.Fatalf("count listings: %v", err)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	roots := make([]string, 0, len(counts))
	for root := range counts {
		roots = append(roots, root)
	}
	sort.Strings(roots)

	fmt.Printf("%-28s %8s %8s\n", "index", "rows", "docs")
	mismatches := 0
	totalRows, totalDocs := 0, 0
	for _, root := range roots {
		index := indexPrefix + root
		docs, err := documentCount(ctx, client, *meili, *apiKey, index)
		if err != nil {
			log.Fatalf("count documents in %s: %v", index, err)
		}
		rows := counts[root]
		totalRows += rows
		totalDocs += docs
		mark := "ok"
		if rows != docs {
			mark = "MISMATCH"
			mismatches++
		}
		fmt.Printf("%-28s %8d %8d  %s\n", index, rows, docs, mark)
	}
	// The legacy fallback index holds documents whose category was unknown when
	// the event arrived (bootstrap ordering). It is reported but never counted
	// as a mismatch: a listing that later lands in its category index has a
	// document in both until the fallback is pruned.
	if docs, err := documentCount(ctx, client, *meili, *apiKey, "listings"); err == nil && docs > 0 {
		fmt.Printf("%-28s %8s %8d  legacy fallback index\n", "listings", "-", docs)
	}

	fmt.Printf("%-28s %8d %8d\n", "TOTAL", totalRows, totalDocs)
	if mismatches > 0 {
		fmt.Fprintf(os.Stderr, "verify-search: %d index(es) out of step — run `make republish` (a lost event), or investigate a delete that was too eager\n", mismatches)
		os.Exit(1)
	}
	fmt.Println("verify-search: index matches the listings table")
}

// documentCount reads an index's numberOfDocuments. Meilisearch answers 404 for
// an index that does not exist yet, which is a legitimate 0 (an empty category).
func documentCount(ctx context.Context, client *http.Client, base, apiKey, index string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/indexes/"+index+"/stats", nil)
	if err != nil {
		return 0, err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		return 0, nil
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var stats struct {
		NumberOfDocuments int `json:"numberOfDocuments"`
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		return 0, err
	}
	return stats.NumberOfDocuments, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
