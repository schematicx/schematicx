// Package repoyaml reads a repository's .factory/repo.yaml: the command that checks its work (check), whether a pull
// request needs a person's approval (review), who merges it (merge) and the comment that asks a reviewer again
// (review_request). Recreates RepoYamlParsing.parseRepoYaml of
// the old engine at 723c29a5.
package repoyaml

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Path is where the settings file sits in a repository.
const Path = ".factory/repo.yaml"

// The values review and merge may take.
const (
	ReviewPersonApproval = "person_approval"
	ReviewNone           = "none"
	MergePerson          = "person"
	MergeFactory         = "factory"
)

// Settings are a repository's factory settings.
type Settings struct {
	// Check is the command that checks the repository's work, nil when the file names none.
	Check []string
	// Review is ReviewPersonApproval or ReviewNone.
	Review string
	// Merge is MergePerson or MergeFactory.
	Merge string
	// ReviewRequest is how a held work item's reviewer is asked again, nil when the file names none.
	ReviewRequest *ReviewRequest
}

// ReviewRequest is the comment posted on a held work item's pull request every Every while Reviewer has not given a
// verdict on its head.
type ReviewRequest struct {
	// Comment is posted verbatim, such as "@coderabbitai review".
	Comment string
	// Reviewer is the reviewer's GitHub login, such as "coderabbitai[bot]", compared case-insensitively.
	Reviewer string
	// Every is the least time between two requests, and between the hold beginning and the first, in whole seconds.
	Every time.Duration
	// Tries is how many requests one hold gets; after the last the hold waits for a person.
	Tries int
}

// The default, least and greatest interval of a review_request, and its default tries: six hours at the default
// interval. The greatest keeps rounding and deadlines far from time.Duration's overflow.
const (
	DefaultReviewRequestEvery = time.Hour
	MinReviewRequestEvery     = time.Minute
	MaxReviewRequestEvery     = 7 * 24 * time.Hour
	DefaultReviewRequestTries = 6
)

// Defaults are the settings of a repository without the file, or with an empty one.
func Defaults() Settings {
	return Settings{Review: ReviewPersonApproval, Merge: MergePerson}
}

// Parse reads data, the content of repo's (owner/repo) settings file, filling the defaults for what it leaves out.
// Each error starts with "<repo> .factory/repo.yaml: ".
func Parse(repo string, data []byte) (Settings, error) {
	settings, err := parse(data)
	if err != nil {
		return Settings{}, fmt.Errorf("%s %s: %w", repo, Path, err)
	}
	return settings, nil
}

func parse(data []byte) (Settings, error) {
	settings := Defaults()
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Settings{}, fmt.Errorf("not valid YAML: %w", err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return settings, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.ShortTag() == "!!null" {
		return settings, nil
	}
	if root.Kind != yaml.MappingNode {
		return Settings{}, errors.New("must be a mapping")
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		var err error
		switch key.Value {
		case "check":
			settings.Check, err = check(value)
		case "review":
			settings.Review, err = oneOf(value, "review", ReviewPersonApproval, ReviewNone)
		case "merge":
			settings.Merge, err = oneOf(value, "merge", MergePerson, MergeFactory)
		case "review_request":
			settings.ReviewRequest, err = reviewRequest(value)
		default:
			err = fmt.Errorf("unknown setting %s (known: check, merge, review, review_request)", key.Value)
		}
		if err != nil {
			return Settings{}, err
		}
	}
	return settings, nil
}

func check(node *yaml.Node) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, errors.New("check must be a list of text")
	}
	if len(node.Content) == 0 {
		return nil, errors.New("check must not be empty or blank")
	}
	command := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
			return nil, errors.New("check must be a list of text")
		}
		if strings.TrimSpace(item.Value) == "" {
			return nil, errors.New("check must not be empty or blank")
		}
		command = append(command, item.Value)
	}
	return command, nil
}

func reviewRequest(node *yaml.Node) (*ReviewRequest, error) {
	if node.Kind != yaml.MappingNode {
		return nil, errors.New("review_request must be a mapping")
	}
	request := ReviewRequest{Every: DefaultReviewRequestEvery, Tries: DefaultReviewRequestTries}
	var hasComment, hasReviewer bool
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		var err error
		switch key.Value {
		case "comment":
			hasComment = true
			request.Comment, err = nonBlankText(value, "review_request comment")
		case "reviewer":
			hasReviewer = true
			request.Reviewer, err = nonBlankText(value, "review_request reviewer")
		case "every":
			request.Every, err = every(value)
		case "tries":
			request.Tries, err = tries(value)
		default:
			err = fmt.Errorf("review_request: unknown setting %s (known: comment, every, reviewer, tries)", key.Value)
		}
		if err != nil {
			return nil, err
		}
	}
	if !hasComment {
		return nil, errors.New("review_request needs a comment")
	}
	if !hasReviewer {
		return nil, errors.New("review_request needs a reviewer")
	}
	return &request, nil
}

func nonBlankText(node *yaml.Node, name string) (string, error) {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" || strings.TrimSpace(node.Value) == "" {
		return "", fmt.Errorf("%s must be non-blank text", name)
	}
	return node.Value, nil
}

func every(node *yaml.Node) (time.Duration, error) {
	if node.Kind != yaml.ScalarNode {
		return 0, fmt.Errorf("review_request every must be a duration such as 30m or 1h, not %s", describe(node))
	}
	d, err := time.ParseDuration(node.Value)
	if err != nil {
		return 0, fmt.Errorf("review_request every must be a duration such as 30m or 1h, not %s", node.Value)
	}
	if d < MinReviewRequestEvery {
		return 0, fmt.Errorf("review_request every must be at least 1m, not %s", node.Value)
	}
	if d > MaxReviewRequestEvery {
		return 0, fmt.Errorf("review_request every must be at most 168h, not %s", node.Value)
	}
	// Rounded up to whole seconds as the store keeps it, so an interval read back equals the one named.
	return (d + time.Second - 1).Truncate(time.Second), nil
}

func tries(node *yaml.Node) (int, error) {
	n, err := strconv.Atoi(node.Value)
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!int" || err != nil || n < 1 {
		return 0, fmt.Errorf("review_request tries must be a positive whole number, not %s", describe(node))
	}
	return n, nil
}

// oneOf is node's value when it is a or b, and an error naming key otherwise.
func oneOf(node *yaml.Node, key, a, b string) (string, error) {
	if node.Kind == yaml.ScalarNode && (node.Value == a || node.Value == b) && node.ShortTag() == "!!str" {
		return node.Value, nil
	}
	return "", fmt.Errorf("%s must be %s or %s, not %s", key, a, b, describe(node))
}

func describe(node *yaml.Node) string {
	switch node.Kind {
	case yaml.SequenceNode:
		return "a list"
	case yaml.MappingNode:
		return "a mapping"
	case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode:
		fallthrough
	default:
		return node.Value
	}
}
