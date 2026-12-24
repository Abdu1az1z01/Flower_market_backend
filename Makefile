.PHONY: run demo test test-mongo vet openapi superadmin docker

run:            ## API against local MongoDB
	go run ./cmd/api
demo:           ## API with in-memory store + demo data (no MongoDB needed)
	STORE=memory SEED_DEMO=true go run ./cmd/api
test:           ## unit + HTTP tests on the in-memory store
	go test ./...
test-mongo:     ## same tests against a real MongoDB
	TEST_MONGO_URI=mongodb://localhost:27017/?replicaSet=rs0\&directConnection=true go test ./internal/service/ -count=1
vet:
	go vet ./...
openapi:        ## regenerate api/openapi.json from the route table
	go run ./cmd/openapi > api/openapi.json
superadmin:     ## one-time Super Admin setup (FR-1.4)
	go run ./cmd/seed-superadmin
docker:
	docker compose -f deploy/docker-compose.yml up --build
