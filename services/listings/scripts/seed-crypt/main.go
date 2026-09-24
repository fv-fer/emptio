// Command seed-crypt encrypts/decrypts seed data files with the symmetric seedencrypt
// format. It runs on the HOST (never in the seeding containers) and backs
// `make seed-encrypt` / `make seed-decrypt`; the passphrase comes from SEED_PASSPHRASE.
//
// Decrypted JSON is re-indented so the output is readable rather than one long line;
// non-JSON content passes through byte-identical.
//
//	go run ./services/listings/scripts/seed-crypt -encrypt -in x.json -out x.json.enc
//	go run ./services/listings/scripts/seed-crypt -decrypt -in x.json.enc -out x.json
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/fv-fer/emptio/internal/pkg/seedencrypt"
)

func main() {
	encrypt := flag.Bool("encrypt", false, "encrypt -in into -out")
	decrypt := flag.Bool("decrypt", false, "decrypt -in into -out")
	in := flag.String("in", "", "input file")
	out := flag.String("out", "", "output file")
	flag.Parse()

	if *in == "" || *out == "" || *encrypt == *decrypt {
		log.Fatal("usage: seed-crypt -encrypt|-decrypt -in FILE -out FILE")
	}
	passphrase := os.Getenv("SEED_PASSPHRASE")
	if passphrase == "" {
		log.Fatal("SEED_PASSPHRASE is not set (add it to .env — see .env.example)")
	}

	data, err := os.ReadFile(*in)
	if err != nil {
		log.Fatalf("read %s: %v", *in, err)
	}

	var outData []byte
	if *encrypt {
		outData, err = seedencrypt.Encrypt(data, passphrase)
	} else {
		outData, err = seedencrypt.Decrypt(data, passphrase)
		if err == nil {
			outData = prettyJSON(outData)
		}
	}
	if err != nil {
		log.Fatalf("seed-crypt: %v", err)
	}
	if err := os.WriteFile(*out, outData, 0o644); err != nil {
		log.Fatalf("write %s: %v", *out, err)
	}
	fmt.Printf("seed-crypt: %s %s → %s (%d bytes)\n",
		map[bool]string{true: "encrypted", false: "decrypted"}[*encrypt], *in, *out, len(outData))
}

// prettyJSON re-indents JSON plaintext with two spaces (plus a trailing
// newline) so decrypted seed files are human-readable. Content that is not
// valid JSON is returned unchanged.
func prettyJSON(data []byte) []byte {
	if !json.Valid(data) {
		return data
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return data
	}
	buf.WriteByte('\n')
	return buf.Bytes()
}
