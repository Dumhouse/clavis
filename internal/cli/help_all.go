package cli

import (
	"fmt"
	"strings"
)

// renderPlainReference writes the whole CLI reference as plain markdown with
// no colors, boxes or HTML, for AI assistants and anyone who wants to read or
// search every command in one place.
func renderPlainReference(ref *Reference) string {
	var b strings.Builder
	b.WriteString("# Clavis CLI reference\n\n")
	b.WriteString("Clavis is an open-source secrets manager. Commands that take a project use\n")
	b.WriteString("`.clavis.yaml` in the folder (written by `clavis setup` or `clavis init`), or the\n")
	b.WriteString("global flags below. Add `--json` to most commands for machine-readable output.\n")
	b.WriteString("Commands that ask questions only do so in a terminal; in scripts pass flags.\n\n")

	if len(ref.GlobalFlags) > 0 {
		b.WriteString("## Global flags\n\n")
		writePlainFlags(&b, ref.GlobalFlags)
	}
	for _, group := range ref.Groups {
		fmt.Fprintf(&b, "## %s\n\n", group.Title)
		if group.Description != "" {
			b.WriteString(group.Description + "\n\n")
		}
		for i := range ref.Commands {
			command := &ref.Commands[i]
			if command.Group == group.ID {
				writePlainCommand(&b, command)
			}
		}
	}
	for _, topic := range ref.Topics {
		fmt.Fprintf(&b, "## Topic: %s\n\n%s\n\n", topic.Title, strings.TrimSpace(topic.Body))
		writePlainExamples(&b, topic.Examples)
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func writePlainCommand(b *strings.Builder, command *RefCommand) {
	fmt.Fprintf(b, "### clavis %s\n\n", command.Path)
	fmt.Fprintf(b, "Usage: `%s`\n\n", command.Usage)
	if len(command.Aliases) > 0 {
		fmt.Fprintf(b, "Aliases: %s\n\n", strings.Join(command.Aliases, ", "))
	}
	if description := strings.TrimSpace(command.Description); description != "" {
		b.WriteString(description + "\n\n")
	} else if command.Summary != "" {
		b.WriteString(command.Summary + "\n\n")
	}
	if len(command.Flags) > 0 {
		b.WriteString("Flags:\n\n")
		writePlainFlags(b, command.Flags)
	}
	writePlainExamples(b, command.Examples)
	if notes := strings.TrimSpace(command.Notes); notes != "" {
		b.WriteString(notes + "\n\n")
	}
}

func writePlainFlags(b *strings.Builder, flags []RefFlag) {
	for _, flag := range flags {
		name := "--" + flag.Name
		if flag.Shorthand != "" {
			name = "-" + flag.Shorthand + ", " + name
		}
		line := "- `" + name
		if flag.Type != "" && flag.Type != "bool" {
			line += " " + flag.Type
		}
		line += "`: " + flag.Usage
		if flag.Default != "" && flag.Default != "false" {
			line += " (default " + flag.Default + ")"
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n")
}

func writePlainExamples(b *strings.Builder, examples []RefExample) {
	for _, example := range examples {
		if example.Title != "" {
			fmt.Fprintf(b, "%s:\n\n", example.Title)
		}
		fmt.Fprintf(b, "```sh\n%s\n```\n\n", strings.TrimSpace(example.Run))
	}
}

// renderLLMsIndex is the short llms.txt entry point published with the docs.
func renderLLMsIndex() string {
	return "# Clavis\n\n" +
		"> Open-source secrets management for people, machines and AI agents. Secrets are injected as environment variables with `clavis run`, never written to disk.\n\n" +
		"## CLI\n\n" +
		"- [Full CLI reference in one file](" + docsSiteURL + "llms-full.txt): every command, flag and example as plain markdown\n" +
		"- [CLI reference pages](" + docsReferenceURL + "): one page per command\n" +
		"- Offline: run `clavis help --all` (or `--all --json`) for the same reference from the installed version\n\n" +
		"## Start here\n\n" +
		"- [Quickstart](" + docsSiteURL + "quickstart): install, sign in, link a folder, run with secrets\n" +
		"- [CI and non-interactive use](" + docsSiteURL + "ci): machine identities and tokens\n" +
		"- [AI agents](" + docsSiteURL + "agents): MCP server and agent identities\n"
}

const docsSiteURL = "https://dumhouse.github.io/clavis/"
