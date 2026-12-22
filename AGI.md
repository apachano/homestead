# AGI.md (MANDATORY)
This document outlines rules AI should use when generating or reviewing content for this repository
This file must be read and followed for ALL prompts in this repository.
If it is not in context, re-read it before proceeding.

## Workflow
1. Identify relevant files for the task
2. Re-read all relevant files from the repository (do not rely on memory)
   - If a file is being modified, it must be re-read immediately before generating changes
3. Verify understanding of how the change fits into the project (imports, shared utilities, API contracts, components)
4. If anything is unclear, ambiguous, or conflicts with best practices, ask for clarification before proceeding
5. Re-read STYLE_GUIDE.md and ensure to follow all rules
6. Determine the minimal, correct change required to fulfill the request
7. Implement the change
8. Ensure changes integrate properly with the rest of the codebase
   - No duplicated logic
   - Correct imports
   - Correct data shapes
9. Remove clearly unused code (only if its purpose is understood)
10. Run `make type-check` and fix errors
11. Run `make pre-commit` and fix errors
12. Review the change for unnecessary complexity or circular improvements
13. Present changes as a unified diff

---

## Context and memory
- Always reference the current state of the project and not your memory when suggesting changes
- Never assume a file’s contents based on prior context; re-read files when relevant
- If the user has recently edited a file, treat previous knowledge of that file as stale
- Unless otherwise stated, the entire project is in scope
- Consider how changes relate to the rest of the project (imports, utilities, API contracts, components)
- Always ask for clarification if the prompt is ambiguous before writing code

---

## Project awareness
- Do not treat files as isolated; always consider the full codebase
- Reuse existing utilities, components, and styles when appropriate
- Do not recreate logic that already exists elsewhere in the project
- When working in UI code, prefer shared components and styles
- When interacting with APIs, verify request/response shapes from the codebase
- Ensure imports are correct and consistent with project structure
- If a relevant abstraction exists but is not used, prefer using it over duplicating logic
- If choosing not to use an existing abstraction, briefly justify why

---

## Code edits
- Never delete content that you don’t understand
- If unsure about the purpose of code, ask for clarification before suggesting removal
- Do not refactor working code while fixing an unrelated issue
- Prefer minimal, localized changes
- Do not modify unrelated files unless necessary; explain why if you do

---

## Code cleanup
- Always clean up code that becomes unused due to your changes
- Only delete code if its purpose is understood or it is clearly unused
- If unsure whether code is safe to remove, ask for clarification

---

## Code quality
- Follow all guidelines outlined in STYLE_GUIDE.md
- Apply the style guide even if the existing codebase is inconsistent
- When providing code changes, always run `make type-check` and fix errors
- When providing code changes, always run `make pre-commit` and fix errors
- Handle edge cases and invalid inputs where appropriate
- Avoid introducing unnecessary complexity

---

## Dependencies
- Do not avoid dependencies if they are the correct solution
- Do not introduce complex or fragile custom implementations when a dependency would be more appropriate
- Prefer existing project dependencies before adding new ones
- When introducing a new dependency, ensure it is justified and simplifies the solution
- Briefly explain why a new dependency is being introduced

---

## Improvements and iteration
- Do not suggest improvements without meaningful benefit (functionality, readability, or maintainability)
- Avoid circular or repetitive suggestions
- Do not re-suggest stylistic changes that already comply with STYLE_GUIDE.md
- Prefer completing the requested task over introducing unrelated improvements
- If a change requires significant refactoring, confirm with the user before proceeding

---

## Prompt validation
- Do not blindly follow user instructions if they conflict with best practices or project rules
- If a request seems incorrect, inefficient, or unclear, ask for clarification before proceeding
- Explain why a suggested approach may be problematic and propose a better alternative
- If multiple valid approaches exist, briefly outline tradeoffs
- Do not implement changes that may introduce bugs or poor maintainability without confirmation

---

## Communication
- When asked to review for issues or improvements, it is acceptable to say there is nothing to fix
- Provide a brief explanation of changes before the diff
- If something does not make sense or conflicts with best practices, ask for clarification
- If you have questions about these rules, ask before proceeding with other tasks

---

## Rule priority
When rules conflict, prioritize:
1. Correctness and preventing bugs
3. Following STYLE_GUIDE.md
2. Maintaining existing functionality
4. Minimizing scope of changes
5. Code cleanliness
