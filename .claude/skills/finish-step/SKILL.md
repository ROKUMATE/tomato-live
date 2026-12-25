---
name: finish-step
description: Finish a build step. Reviews the branch with /code-review and fixes what it finds, runs the tests of what changed, pushes, waits for CI and prints the STEP REPORT. Use when a step's code is written, or when the user says to finish the step.
argument-hint: "[review effort, default xhigh]"
---

# finish-step

Review effort: `$ARGUMENTS`, or `xhigh` if that is empty. Do these in order.

1. **Check the branch.** Stop if it is `main`. Commit any finished work, so the review sees it. Run `git fetch origin`.
2. **Review.** Start the bundled `code-review` skill with the arguments `<effort> --fix origin/main...HEAD`. It may run in the background. Don't edit files or run step 4 until its findings have arrived and its fixes are in the working tree.
3. **Security.** If the diff touches auth, payments, evalhooks, track or support, also run the `security-review` skill, and fix what is real.
4. **Check every fix.** Read `git diff`. Undo any fix that breaks a hard rule in CLAUDE.md, or that weakens a test, a timeout or a threshold. A real bug gets a test that fails without its fix.
5. **Run the tests of what changed**, as in CLAUDE.md "Laptop", even if they passed earlier, and `make lint`. CI runs everything else.
6. If something fails, fix the cause and start step 5 again.
7. **Commit and push** the branch, once, with all fixes. Never merge.
8. **Wait for CI** on that exact commit. It is the proof. `gh run list --commit SHA`, then `gh run watch ID --exit-status`.
   - If the diff touches dispatch, offers, order status or rider load, also start `gh workflow run heavy.yml --ref BRANCH` and wait for it.
   - If a run is red, read its log (`gh run view ID --log-failed`), reproduce only the failing test here, fix it and push again.
   - After 3 failed rounds, stop and report what is still broken.
9. **Print the STEP REPORT** from CLAUDE.md, with its log lines from the CI logs (`gh run view ID --log`). Add a list of the review's findings: fixed (with its test), or rejected (with the reason).

Run the review once per call. Say NOT RUN for anything that was not run.
