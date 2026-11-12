.PHONY: build

build:
	go build -o esap ./cmd/esap && go install ./cmd/esap
