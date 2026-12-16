package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	repoQuestion       = "Local path to the repository"
	githubQuestion     = "GitHub owner/repo"
	exampleQuestion    = "Copy the minimal example into the home?"
	definitionQuestion = "Path to the definition folder"
)

var errNoAnswer = errors.New("stdin ended before an answer")

type prompter struct {
	in  *bufio.Reader
	out io.Writer
}

// ask prints question, with def in brackets when there is one, and returns the trimmed line read. An empty line or the
// end of input gives def; without def, an empty line asks again and the end of input is errNoAnswer.
func (p prompter) ask(question, def string) (string, error) {
	for {
		if def != "" {
			fmt.Fprintf(p.out, "%s [%s]: ", question, def)
		} else {
			fmt.Fprintf(p.out, "%s: ", question)
		}
		line, err := p.in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read the answer to %q: %w", question, err)
		}
		ended := err != nil
		if ended {
			fmt.Fprintln(p.out)
		}
		if answer := strings.TrimSpace(line); answer != "" {
			return answer, nil
		}
		if def != "" {
			return def, nil
		}
		if ended {
			return "", fmt.Errorf("%w to %q", errNoAnswer, question)
		}
	}
}

// askYesNo asks question with yes as the default, asking again for an answer that is neither yes nor no.
func (p prompter) askYesNo(question string) (bool, error) {
	for {
		answer, err := p.ask(question, "Y/n")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "y/n", "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
}
