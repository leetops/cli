package scenario

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// allowedBases are the images a scenario can start from.
var allowedBases = regexp.MustCompile(`^(ghcr\.io/leetops/base-[a-z0-9-]+|debian|python|node|nginx|postgres|redis):[A-Za-z0-9._-]+$`)

// checkDockerfile rejects the instructions that would let a build do more than
// prepare an image from an allowed base, and the files that the build does not
// copy.
func checkDockerfile(text string, files map[string][]byte) error {
	var errs []error
	fail := func(line int, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: line %d: %s", DockerFile, line, fmt.Sprintf(format, args...)))
	}

	copied := map[string]bool{DockerFile: true}
	stages := make(map[string]bool)
	froms := 0
	for _, in := range instructions(text) {
		if in.heredoc {
			fail(in.line, "heredocs are not allowed, use a script")
			continue
		}
		args := strings.Fields(in.args)
		switch in.name {
		case "#":
			fail(in.line, "parser directives are not allowed")
		case "FROM":
			froms++
			if len(args) == 0 || !allowedBases.MatchString(args[0]) && !stages[args[0]] {
				fail(in.line, "the base image is not allowed: %s", in.args)
			}
			if len(args) == 3 && strings.EqualFold(args[1], "AS") {
				stages[args[2]] = true
			}
		case "RUN":
			if strings.HasPrefix(in.args, "--") {
				fail(in.line, "RUN options are not allowed")
			}
		case "COPY":
			for len(args) > 0 && strings.HasPrefix(args[0], "--") {
				option, value, _ := strings.Cut(args[0], "=")
				if option != "--chown" && option != "--chmod" && (option != "--from" || !stages[value]) {
					fail(in.line, "COPY option is not allowed: %s", args[0])
				}
				if option == "--from" {
					args = nil
					break
				}
				args = args[1:]
			}
			if len(args) > 0 && strings.HasPrefix(args[0], "[") {
				fail(in.line, "write COPY without brackets")
				continue
			}
			for _, source := range args[:max(len(args)-1, 0)] {
				if !markCopied(source, files, copied) {
					fail(in.line, "%s does not exist or is not available to the build", source)
				}
			}
		case "ENV", "WORKDIR", "USER", "EXPOSE", "CMD", "ENTRYPOINT":
		default:
			fail(in.line, "%s is not allowed", in.name)
		}
	}
	if froms == 0 {
		errs = append(errs, fmt.Errorf("%s: must start with FROM", DockerFile))
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !copied[name] {
			errs = append(errs, fmt.Errorf("%s: unknown file, the Dockerfile does not copy it", name))
		}
	}
	return errors.Join(errs...)
}

// markCopied marks the files that a COPY source refers to and reports whether
// there are any.
func markCopied(source string, files map[string][]byte, copied map[string]bool) bool {
	source = path.Clean(strings.TrimPrefix(source, "/"))
	found := false
	for name := range files {
		match, _ := path.Match(source, name)
		if match || strings.HasPrefix(name, source+"/") {
			copied[name] = true
			found = true
		}
	}
	return found
}

type instruction struct {
	line    int
	name    string
	args    string
	heredoc bool
}

var (
	directive = regexp.MustCompile(`^#\s*[a-zA-Z]+\s*=`)
	heredoc   = regexp.MustCompile(`<<-?\s*["']?[A-Za-z_]`)
)

// instructions splits a Dockerfile into instructions, joining continued lines.
// Parser directives are returned with the name "#".
func instructions(text string) []instruction {
	var out []instruction
	var current *instruction
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			if len(out) == 0 && current == nil && directive.MatchString(line) {
				out = append(out, instruction{line: i + 1, name: "#"})
			}
			continue
		}
		if line == "" {
			continue
		}
		body, continued := strings.CutSuffix(line, "\\")
		if current == nil {
			name, args, _ := strings.Cut(strings.ReplaceAll(body, "\t", " "), " ")
			current = &instruction{line: i + 1, name: strings.ToUpper(name), args: args}
		} else {
			current.args += " " + strings.TrimSpace(body)
		}
		if !continued {
			current.heredoc = (current.name == "RUN" || current.name == "COPY") && heredoc.MatchString(current.args)
			out = append(out, *current)
			current = nil
		}
	}
	if current != nil {
		out = append(out, *current)
	}
	for i := range out {
		out[i].args = strings.TrimSpace(out[i].args)
	}
	return out
}
