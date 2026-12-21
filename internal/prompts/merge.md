<<gym:merge v1>>
You are grouping evidence from AI-assisted work sessions into SKILLS a person could practise.
Each line below is one episode: a concept the human worked with, how involved they were,
and what happened. Episodes come from different chunks and sessions; many describe the
same underlying skill in different words.

Do not use any tools. Reply with JSON only.

## Task
1. Group episodes into skills. One skill = one family of transferable know-how that a single
   practice set can train (for example "certificate chain validation", "allowable costs in grant
   budgets", "time zone handling in data pipelines"). Not a project, not a tool name, not a
   whole field.
2. Reuse an existing key from KNOWN SKILLS when a group is the same skill; otherwise make a new
   key: lowercase kebab-case, at most 40 characters.
3. For each skill write:
   - title: at most 60 characters, plain words, no project or company names.
   - sentence: one sentence saying what the person will be able to do after practising it,
     starting with a verb (Diagnose, Predict, Decide, Build, Explain, Write, Judge…).
   - domain: 1 to 3 words (e.g. "data engineering", "grant writing", "networking").
   - shape: "whole" if the human delegated the skill end to end; "drills" if they handled the
     whole but got stuck on specific sub-steps; "both" if both happened.
   - stuck_points: short phrases for the sub-steps marked stuck (may be empty).
   - episodes: the ids of its episodes.
4. Leave out groups made only of "lookup" episodes or only "deliberate" delegation; list their
   ids under "dropped".

Every episode id belongs to at most one skill.

## Reply format
```json
{"skills":[{"key":"","title":"","sentence":"","domain":"","shape":"whole","stuck_points":[],"episodes":[""]}],"dropped":[""]}
```

## KNOWN SKILLS (key: title)
{{PROFILE}}

## EPISODES (id | session label, see the key above the list | kind | delegation | concept | summary)
{{EPISODES}}
