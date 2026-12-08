.PHONY: test lint demo

RUN = go run ./plugin/scripts

test:
	test -z "$$(gofmt -l plugin tests examples/checkout examples/inventory)"
	go vet ./...
	go test -race -count=1 ./...

lint:
	claude plugin validate ./plugin --strict
	claude plugin validate . --strict

# checkout and s3_exporter have findings, so -fail exits 1 there. inventory
# and the fixed exporter must stay quiet under -fail. The cut file must be
# refused with exit 3.
demo:
	$(RUN) examples/checkout
	sh plugin/scripts/run.sh -fail examples/checkout > /dev/null || test $$? -eq 1
	sh plugin/scripts/run.sh -fail examples/s3_exporter > /dev/null || test $$? -eq 1
	$(RUN) -fail examples/inventory examples/s3_exporter-fixed
	sh plugin/scripts/run.sh -fail examples/testdata/cut > /dev/null || test $$? -eq 3
