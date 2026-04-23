#!/bin/bash
set -e

INSTALL_DIR="$HOME/.local/bin"
BINARY_NAME="hennos"

mkdir -p "$INSTALL_DIR"

go build -o "$BINARY_NAME"
cp "$BINARY_NAME" "$INSTALL_DIR/$BINARY_NAME"
rm "$BINARY_NAME"

echo "Installed $BINARY_NAME to $INSTALL_DIR/$BINARY_NAME"
