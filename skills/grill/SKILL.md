---
name: grill
description: Interview the user one question at a time until a vague request has no open decision left, then return it as a goal ready for /my:autopilot. Does not do the task. Use for /my:grill, "grill me", or before handing a vague goal to an agent (要件を詰める, 壁打ち, 質問攻め).
argument-hint: "<idea, request, or a path or URL to it>"
disable-model-invocation: true
---

# Grill

Pin down this request by asking: **$ARGUMENTS** (empty: the request under discussion in this conversation).

Do not start the work. The output is the settled request.

1. **Read first.** Look up every fact in the code, the data and the linked documents; never ask the user for one. When a cheap experiment can settle a choice, run it outside the repository and use what it showed.
2. **List the decisions only the user can make**: the purpose, who it is for, the scope in and out, the behavior in the cases that matter, and what proves it done. Keep the list to yourself.
3. **Ask one question**, in plain chat text: the one whose answer changes the most others. Say what you found that makes it a question, then give your recommended answer and why, worded so that "yes" accepts it. End the turn and wait.
4. **After each answer**, update the list and ask the next question. When an answer is vague, or contradicts an earlier answer or the code, say so and ask again. "Undecided" is an answer: record it as open and move on.
5. **Stop** when no remaining answer would change what gets built, or when the user says that is enough. Return the result below and ask the user to confirm it. A correction reopens the decisions it touches.

The result, in chat:

- **Request**: in the user's own words.
- **Purpose**: why it matters, in one or two sentences.
- **Done criteria**: outcomes someone can observe (a command's output, a screen, a number from the real data), never the agent's own report that it is done.
- **Scope**: in and out.
- **Decisions**: each with its reason.
- **Open**: what is still undecided. Never fill a gap silently.

Adapted from `grilling` (github.com/mattpocock/skills, MIT) and pstack `sharpen` (github.com/cursor/plugins, MIT).
