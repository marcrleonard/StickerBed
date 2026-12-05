SQLC := docker run --rm -v "$(CURDIR):/src" -w /src sqlc/sqlc:1.31.1

.PHONY: sqlc sqlc-check

# Regenerate database/dbq from the queries and migrations.
sqlc:
	$(SQLC) generate

# Fail if the generated code is out of date or a query doesn't match the schema.
sqlc-check:
	$(SQLC) vet
	$(SQLC) diff

.PHONY: desktop app mac-app

# Run the desktop app from source: built-in Postgres, files in the app's
# data folder, no sign-in. Opens the browser.
desktop:
	go run ./cmd/stickerbed desktop

# Run the desktop app in its own window, with USB (libusb is built from
# its source, so it needs only a C compiler).
app:
	CGO_ENABLED=1 go run -tags "wails usb" ./cmd/stickerbed app

# Build dist/Stickerbed.app (on a Mac).
mac-app:
	deploy/macos/build-app.sh
