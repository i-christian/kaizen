# Load environment variables from .env file
ifneq (,$(wildcard ./.env))
    include .env
    export
endif

MIGRATION_DIR = internal/db/schema
DB_URL_R ?= postgres://${DB_USERNAME}:${DB_PASSWORD}@${DB_HOST}:${DB_PORT}/${DB_NAME}?sslmode=disable

# Create a confirm target prerequisite
confirm:
	@echo -n 'Are you sure? [y/N] ' && read ans && [ $${ans:-N} = y ]

# Build the application
all: build test

templ-install:
	@if ! command -v templ > /dev/null; then \
		read -p "Go's 'templ' is not installed on your machine. Do you want to install it? [Y/n] " choice; \
		if [ "$$choice" != "n" ] && [ "$$choice" != "N" ]; then \
			go install github.com/a-h/templ/cmd/templ@latest; \
			if [ ! -x "$$(command -v templ)" ]; then \
				echo "templ installation failed. Exiting..."; \
				exit 1; \
			fi; \
		else \
			echo "You chose not to install templ. Exiting..."; \
			exit 1; \
		fi; \
	fi

tailwind-install:
	@if [ ! -f tailwindcss ]; then curl -sL https://github.com/tailwindlabs/tailwindcss/releases/latest/download/tailwindcss-linux-x64 -o tailwindcss; fi
	@chmod +x tailwindcss

build: tailwind-install templ-install
	@echo "Building..."
	@templ generate
	@./tailwindcss -i frontend/styles/input.css -o frontend/assets/css/output.css
	@go build -ldflags="-s" -o=./bin/main ./cmd/app

# Build specifically for Linux AMD64 (VPS droplet)
build-linux: tailwind-install templ-install
	@echo "Building main application for Linux/AMD64..."
	@templ generate
	@./tailwindcss -i frontend/styles/input.css -o frontend/assets/css/output.css
	@CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -buildvcs=true -o=./bin/tutordue-linux ./cmd/app

# Build the dashboard for Linux
build-dash:
	@echo "Building pgqueue-dash for Linux/AMD64..."
	@CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o=./bin/pgqueue-dash github.com/i-christian/pgqueue/cmd/pgqueue-dash

# Run the application
run:
	@echo "Running with rate limiter enabled..."
	@go run cmd/app

# Test the application
utest:
	@echo "Testing..."
	@go test -v -cover ./internal/...

# Integration testing
itest:
	@echo "Integration testing..."
	@go test -v ./tests/...

# Clean the binary
clean: confirm
	@echo "Cleaning..."
	@rm -f ./bin/main ./bin/tutordue-linux ./bin/pgqueue-dash


# Full database migration status
db-status:
	@echo "Checking database..."
	@GOOSE_DRIVER=postgres GOOSE_DBSTRING="$(DB_URL_R)" goose -dir $(MIGRATION_DIR) status

# Full database migration up
db-up:
	@echo "Starting database migration..."
	@GOOSE_DRIVER=postgres GOOSE_DBSTRING="$(DB_URL_R)" goose -dir $(MIGRATION_DIR) up
	@echo "Database migration complete."	

# Full reset (drop all schemas)
db-reset: confirm
	@echo "Resetting database..."
	@GOOSE_DRIVER=postgres GOOSE_DBSTRING="$(DB_URL_R)" goose -dir $(MIGRATION_DIR) down-to 0
	@echo "Database reset complete."	

# Development Docker
docker-dev-up:
	@echo "Docker building for local..."
	@docker compose -f docker-compose.yml up -d --build

# Shutdown docker
docker-down: confirm
	@echo "Destroying docker containers..."
	@docker compose down

# Deploy to server
deploy: confirm
	@echo "🚀 Starting deployment..."
	@bash ./deploy/deploy.sh

# Create and push a new git tag, with an option to deploy immediately
tag:
	@echo "Recent tags:"
	@git tag --sort=version:refname | tail -n 5
	@echo ""
	@read -p "Enter new version tag (e.g., v1.0.1): " version; \
	if [ -z "$$version" ]; then \
		echo "Error: Version tag cannot be empty."; \
		exit 1; \
	fi; \
	git tag -a $$version -m "Release $$version"; \
	git push origin $$version; \
	echo "✅ Successfully tagged and pushed $$version"; \
	echo ""; \
	read -p "Do you want to deploy this release to production now? [y/N] " deploy_ans; \
	if [ "$${deploy_ans:-N}" = "y" ] || [ "$${deploy_ans:-N}" = "Y" ]; then \
		echo "🚀 Starting deployment..."; \
		bash ./deploy/deploy.sh; \
	else \
		echo "⏭️  Skipping deployment. You can run 'make deploy' later when ready."; \
	fi

# Live Reload
watch:
	@if command -v air > /dev/null; then \
            air; \
            echo "Watching...";\
        else \
            read -p "Go's 'air' is not installed on your machine. Do you want to install it? [Y/n] " choice; \
            if [ "$$choice" != "n" ] && [ "$$choice" != "N" ]; then \
                go install github.com/air-verse/air@latest; \
                air; \
                echo "Watching...";\
            else \
                echo "You chose not to install air. Exiting..."; \
                exit 1; \
            fi; \
        fi

.PHONY: all build run test clean watch tailwind-install templ-install build-linux build-dash db-status db-reset db-up tag deploy
