BINARY := bin/gondolier-operator

.PHONY: all build test vet install-crd deploy clean

all: build

build:
	@mkdir -p bin
	go build -o $(BINARY) ./cmd/operator

test:
	go test -race -v ./...

vet:
	go vet ./...

install-crd:
	kubectl apply -f config/crd/gondolier.io_gondolierplatforms.yaml

deploy: install-crd
	kubectl apply -f config/manager/deployment.yaml
	kubectl apply -f config/rbac/rbac.yaml

e2e-k3d:
	bash scripts/e2e-k3d.sh

clean:
	rm -rf bin
