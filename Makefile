.PHONY: run test gate up down pseudo
run:            ## run API with in-memory store and offline translator
	GLOSSARY=samples/glossary.json go run ./cmd/server
test:
	go test -race ./...
gate:           ## CI localization quality gate
	go run ./cmd/l10n-check -glossary samples/glossary.json samples/*.ts samples/*.xlf
pseudo:
	python3 tools/pseudolocalize.py samples/vehicle_ui_de.ts --glossary samples/glossary.json -o build/vehicle_ui_qps.ts && go run ./cmd/l10n-check -glossary samples/glossary.json build/vehicle_ui_qps.ts
up:
	docker compose up --build
down:
	docker compose down -v
