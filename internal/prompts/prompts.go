package prompts

import (
	_ "embed"
	"strings"
)

//go:embed chapter.md
var chapter string

//go:embed merge.md
var merge string

//go:embed author.md
var author string

//go:embed skill.md
var skill string

//go:embed polish.md
var polish string

// The humanizer skill is by Siqi Chen, MIT License. See humanizer.LICENSE.
//
//go:embed humanizer.md
var humanizer string

func Chapter(chunk string) string {
	return strings.Replace(chapter, "{{CHUNK}}", chunk, 1)
}

func Merge(profile, episodes, focus string) string {
	if focus == "" {
		focus = "(none)"
	}
	return strings.NewReplacer("{{PROFILE}}", profile, "{{EPISODES}}", episodes, "{{FOCUS}}", focus).Replace(merge)
}

type AuthorFields struct {
	Title, Sentence, Domain, Level, Shape, Stuck, Covers, Evidence string
}

func Author(f AuthorFields) string {
	return strings.NewReplacer("{{TITLE}}", f.Title, "{{SENTENCE}}", f.Sentence, "{{DOMAIN}}", f.Domain,
		"{{LEVEL}}", f.Level, "{{SHAPE}}", f.Shape, "{{STUCK}}", f.Stuck, "{{COVERS}}", f.Covers, "{{EVIDENCE}}", f.Evidence).Replace(author)
}

func Polish(draft string) string {
	return strings.NewReplacer("{{SKILL}}", humanizer, "{{DRAFT}}", draft).Replace(polish)
}

func PolishBytes() int { return len(polish) + len(humanizer) }

func Skill(args string) string {
	if args == "" {
		return strings.Replace(skill, "{{ARGS}}", "", 1)
	}
	return strings.Replace(skill, "{{ARGS}}", "User arguments: "+args, 1)
}

func Kind(prompt string) string {
	for _, k := range []string{"chapter", "merge", "author", "polish"} {
		if strings.HasPrefix(prompt, "<<gym:"+k) {
			return k
		}
	}
	return ""
}
