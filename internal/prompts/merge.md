<<gym:merge v2>>
You are grouping evidence from AI-assisted work sessions into SKILLS a person could practise, and
the skills into the main AREAS of the work. Each line below is one episode: a concept the human
worked with, how involved they were, and what happened. The lines are in session order. Episodes
come from different chunks and sessions; many describe the same underlying skill in different
words.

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
   - focus: true only if the skill matches the FOCUS below.
4. Leave out groups made only of "lookup" episodes or only "deliberate" delegation; list their
   ids under "dropped".
5. Name the 1 to 4 main areas. An area is what the sessions are mainly about: the answer to "what
   did you work on there?". Judge an area by how much of the sessions it covers. Do not judge it
   by how much the human delegated. Put the largest area first. For each area write:
   - key: a new kebab-case key, different from all skill keys.
   - title: at most 50 characters, plain words, no project or company names.
   - sentence: one sentence saying what the person can do after a lab that covers the area,
     starting with a verb.
   - domain: 1 to 3 words.
   - skills: the keys of its skills. One realistic task must be able to need them together.
   - focus: true only if the area matches the FOCUS below.
   Leave side topics out of the areas. They stay in "skills".
6. The FOCUS is what the user wants to practise. It changes no other rule: group by the evidence,
   and never write a skill without episodes. List each focus topic that has no matching episode
   under "focus_missing", in the user's words.

Every episode id belongs to at most one skill. Every skill belongs to at most one area.

## Reply format
```json
{"skills":[{"key":"","title":"","sentence":"","domain":"","shape":"whole","stuck_points":[],"episodes":[""],"focus":false}],
"areas":[{"key":"","title":"","sentence":"","domain":"","skills":[""],"focus":false}],
"dropped":[""],"focus_missing":[]}
```

## FOCUS
{{FOCUS}}

## KNOWN SKILLS (key: title)
{{PROFILE}}

## EPISODES (id | session label, see the key above the list | kind | delegation | concept | summary)
{{EPISODES}}
