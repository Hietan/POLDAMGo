LINT_VERSION := 2.16.0
LOCAL_LINT := .tools/golangci-lint-$(LINT_VERSION)
LINT := $(LOCAL_LINT)
CONFIG := .golangci.yml

.PHONY: check tools config-check fmt fmt-check lint vet test

check: fmt-check lint vet test

tools: $(LINT)
	@test "$$($(LINT) version --short)" = "$(LINT_VERSION)" || { echo "Expected golangci-lint v$(LINT_VERSION)" >&2; exit 1; }

$(LOCAL_LINT): scripts/install-lint.sh
	sh $< $(LINT_VERSION) $@

config-check: tools
	$(LINT) config verify -c $(CONFIG)

fmt: config-check
	$(LINT) fmt -c $(CONFIG) ./...

fmt-check: config-check
	$(LINT) fmt -c $(CONFIG) --diff ./...

lint: config-check
	$(LINT) run -c $(CONFIG) ./...

vet:
	go vet ./...

test:
	go test -race -count=1 -cover ./...
