LIGHTHOUSE_UI_DIR := lighthouseui/frontend
NODE_CACHE_DIR := $(HOME)/.cache/goforj

HELP_FUN = %help; while (<>) { /^([A-Za-z0-9_-]+)\s*:.*\#\#(?:@([A-Za-z0-9_-]+))?\s(.*)$$/ or next; push @{$$help{$$2 || "other"}}, [$$1, $$3]; $$width = length($$1) if length($$1) > $$width } print "\e[1;97m$(or $(HELP_NAME),$(notdir $(CURDIR)))\e[0m\n\n"; for $$category (sort keys %help) { print "\e[1;97m$$category\e[0m\n"; for $$entry (@{$$help{$$category}}) { printf "  \e[1;32m%-*s\e[0m  \e[90m%s\e[0m\n", $$width, $$entry->[0], $$entry->[1] } }

help: ##@other Show this help.
	@perl -e '$(HELP_FUN)' $(MAKEFILE_LIST)

##@build
install: ##@build Build lighthouse assets and install goforj.
	$(MAKE) dev-link-deps
	cd $(LIGHTHOUSE_UI_DIR) && npm run build
	CGO_ENABLED=0 go install ./cmd/forj

EVAL_RUNNER ?= /tmp/forj-eval

eval-runner: ##@build Build a provenance-stamped runner for paid Atlas evaluations.
	@set -eu; \
	eval_commit="$$(git rev-parse HEAD)"; \
	if test -n "$$(git status --porcelain)"; then echo "eval-runner requires a clean checkout" >&2; exit 1; fi; \
	eval_output="$(EVAL_RUNNER)"; \
	case "$$eval_output" in /*) ;; *) eval_output="$$PWD/$$eval_output" ;; esac; \
	eval_source="$$(mktemp -d)"; \
	trap 'rm -rf "$$eval_source"' EXIT; \
	git archive --output "$$eval_source/source.tar" "$$eval_commit"; \
	tar -xf "$$eval_source/source.tar" -C "$$eval_source"; \
	rm "$$eval_source/source.tar"; \
	cd "$$eval_source"; \
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-X goforj.dev/version.Version=devel -X goforj.dev/version.Commit=$$eval_commit -X goforj.dev/version.BuildDirty=false" -o "$$eval_output" ./cmd/forj

##@dev
.PHONY: deps dev-link-deps dev-cli
deps: dev-link-deps

dev-link-deps: ##@dev Symlink cached node_modules for Lighthouse and all template frontends.
	@bash scripts/link-frontend-deps.sh "$(NODE_CACHE_DIR)" "$(LIGHTHOUSE_UI_DIR)"

dev-cli: ##@dev Install forj and rebuild on Go, module, and embedded file changes.
	@command -v wgo >/dev/null || { echo 'Install wgo with go install github.com/bokwoon95/wgo@v0.6.3' >&2; exit 1; }
	@$(MAKE) dev-link-deps
	@echo 'Watching CLI sources and embedded files. Press Ctrl+C to stop.'
	@CGO_ENABLED=0 wgo -debounce 250ms \
		-file '\.go$$|^go\.(mod|sum)$$|^templates/' \
		-file '^internal/atlas/eval/(coverage\.yaml|evaluations/[^/]+/(evaluation\.yaml|prompt\.md))$$' \
		-file '^internal/scenarios/specs/.*\.yaml$$|^internal/forj/(dev_scripts/.*\.sh|testdata/modelgen/.*\.go\.tmpl)$$' \
		-xdir '^(integration|tools|docs|bin)(/|$$)' \
		-xfile '(^|/)(\.DS_Store|[^/]*~|.*\.sw[op])$$' \
		bash scripts/install-dev-cli.sh

watch: ##@dev Reinstall the CLI when Go files change.
	CGO_ENABLED=0 wgo go install ./cmd/forj
