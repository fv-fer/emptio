#!/usr/bin/env bash
# Phase 6 E2E: trust-service scoring + category suggestion via the gateway.
set -euo pipefail
BASE=http://localhost:8080
EMAIL="trust-e2e-$(date +%s%N)@test.c"
TOKEN=$(curl -s -X POST $BASE/api/v1/auth/register -d "{\"email\":\"$EMAIL\",\"password\":\"secret123\",\"name\":\"Ann\"}" | python3 -c "import sys,json; print(json.load(sys.stdin)['tokens']['access_token'])")
CAT=electronics
LOC=test-city
echo "token ok: ${TOKEN:0:12}..."

# 1. Legit listing: normal price, with image -> score < 60, no trust.flagged
LEGIT=$(curl -s -X POST $BASE/api/v1/listings -H "Authorization: Bearer $TOKEN" -d "{\"title\":\"Canon EOS R6 barely used\",\"price_cents\":1200000,\"category_id\":\"$CAT\",\"location_id\":\"$LOC\",\"image_urls\":[\"http://minio/media/1.webp\"]}" | python3 -c "import sys,json; print(json.load(sys.stdin)['id'])")
echo "legit listing: $LEGIT"

# 2. Scammy listing: iphone 99EUR, keyword, no image -> flagged, score >= 60
SCAM=$(curl -s -X POST $BASE/api/v1/listings -H "Authorization: Bearer $TOKEN" -d "{\"title\":\"iphone 15 brand new 99 eur bank transfer only\",\"price_cents\":9900,\"category_id\":\"$CAT\",\"location_id\":\"$LOC\"}" | python3 -c "import sys,json; print(json.load(sys.stdin)['id'])")
echo "scammy listing: $SCAM"

# 3. Sofa listing: keyword -> suggested_category furniture
SOFA=$(curl -s -X POST $BASE/api/v1/listings -H "Authorization: Bearer $TOKEN" -d "{\"title\":\"ikea sofa great condition\",\"price_cents\":150000,\"category_id\":\"furniture\",\"location_id\":\"$LOC\",\"image_urls\":[\"http://minio/2.webp\"]}" | python3 -c "import sys,json; print(json.load(sys.stdin)['id'])")
echo "sofa listing: $SOFA"

# give the consumer a moment to process (it also replays topic history first)
sleep 4

echo "--- legit score ---"
curl -s $BASE/api/v1/trust/listings/$LEGIT -H "Authorization: Bearer $TOKEN" | python3 -m json.tool
echo "--- scammy score ---"
curl -s $BASE/api/v1/trust/listings/$SCAM -H "Authorization: Bearer $TOKEN" | python3 -m json.tool
echo "--- sofa score ---"
curl -s $BASE/api/v1/trust/listings/$SOFA -H "Authorization: Bearer $TOKEN" | python3 -m json.tool
