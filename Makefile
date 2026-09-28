.PHONY: fmt fmt-check

# Formatters are pinned as tool deps in go.mod; run via `go tool`.
fmt:
	go tool gofumpt -w .
	go tool ghokin --config .ghokin.yml fmt replace features

fmt-check:
	@out=$$(go tool gofumpt -l .); if [ -n "$$out" ]; then echo "gofumpt: needs formatting:"; echo "$$out"; exit 1; fi
	go tool ghokin --config .ghokin.yml check features
