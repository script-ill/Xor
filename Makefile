embed-migrations:
	mkdir -p internal/store/migrations
	cp schema/*.sql internal/store/migrations/

tidy:
	go mod tidy

build: embed-migrations
	go build -o xor ./cmd/xor

run: build
	./xor serve --db "$${XOR_DSN}"

clean:
	rm -f xor
	rm -rf internal/store/migrations
