package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// detectRunCommand guesses the usual dev command for the project in dir, for
// the `run:` default that clavis init writes. It returns "" when unsure.
func detectRunCommand(dir string) string {
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	switch {
	case denoDevTask(dir, exists):
		return "deno task dev"
	case exists("package.json"):
		return nodeRunCommand(dir, exists)
	case exists("bin/rails") && exists("bin/dev"):
		return "bin/dev"
	case exists("bin/rails"):
		return "bin/rails server"
	case exists("Procfile.dev"):
		return "foreman start -f Procfile.dev"
	case exists("mix.exs"):
		return "mix phx.server"
	case exists("manage.py"):
		if exists("uv.lock") {
			return "uv run python manage.py runserver"
		}
		return "python manage.py runserver"
	case exists("artisan"):
		return "php artisan serve"
	case exists("go.mod"):
		return "go run ."
	case exists("Cargo.toml"):
		return "cargo run"
	case exists("mvnw"):
		return "./mvnw spring-boot:run"
	case exists("gradlew"):
		return "./gradlew bootRun"
	case exists("compose.yaml"), exists("compose.yml"), exists("docker-compose.yml"), exists("docker-compose.yaml"):
		return "docker compose up"
	}
	return ""
}

// denoDevTask reports whether dir has a deno.json or deno.jsonc declaring a
// "dev" task. deno.jsonc allows comments and trailing commas, so it is
// preprocessed before encoding/json reads it.
func denoDevTask(dir string, exists func(string) bool) bool {
	for _, name := range []string{"deno.json", "deno.jsonc"} {
		if !exists(name) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: the user's own project file
		if err != nil {
			continue
		}
		var config struct {
			Tasks map[string]json.RawMessage `json:"tasks"`
		}
		if json.Unmarshal(stripJSONC(raw), &config) != nil {
			continue
		}
		if _, ok := config.Tasks["dev"]; ok {
			return true
		}
	}
	return false
}

// stripJSONC turns the JSONC that deno.jsonc allows into plain JSON: it drops
// // and /* */ comments and trailing commas, leaving string literals alone.
func stripJSONC(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	inString, escaped := false, false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case inString:
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(raw) && raw[i+1] == '/':
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			if i < len(raw) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(raw) && raw[i+1] == '*':
			i += 2
			for i+1 < len(raw) && !(raw[i] == '*' && raw[i+1] == '/') {
				i++
			}
			i++
		default:
			out = append(out, c)
		}
	}
	return dropTrailingCommas(out)
}

// dropTrailingCommas removes a comma followed only by whitespace and a closing
// brace or bracket.
func dropTrailingCommas(in []byte) []byte {
	out := make([]byte, 0, len(in))
	inString, escaped := false, false
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case inString:
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
			out = append(out, c)
		case c == ',':
			j := i + 1
			for j < len(in) && (in[j] == ' ' || in[j] == '\t' || in[j] == '\n' || in[j] == '\r') {
				j++
			}
			if j < len(in) && (in[j] == '}' || in[j] == ']') {
				continue
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}

func nodeRunCommand(dir string, exists func(string) bool) string {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json")) //nolint:gosec // G304: the user's own project file
	if err != nil {
		return ""
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return ""
	}
	manager := "npm"
	switch {
	case exists("pnpm-lock.yaml"):
		manager = "pnpm"
	case exists("yarn.lock"):
		manager = "yarn"
	case exists("bun.lockb"), exists("bun.lock"):
		manager = "bun"
	}
	for _, script := range []string{"dev", "start"} {
		if _, ok := pkg.Scripts[script]; ok {
			if manager == "npm" && script == "start" {
				return "npm start"
			}
			return manager + " run " + script
		}
	}
	return ""
}
