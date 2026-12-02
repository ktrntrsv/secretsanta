package main

import "os"

// Release builds replace this file through a temporary Go build overlay.
// Never put a real token in the repository or linker flags.
var embeddedToken = ""

func configuredToken() string {
	if token := os.Getenv("TELEGRAM_BOT_TOKEN"); token != "" {
		return token
	}
	return embeddedToken
}
