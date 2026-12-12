# Grok lane design

[Overview and quick start](../README.md) · [Worktrees and routing](worktrees-and-routing.md) · [Admission and guards](admission-and-guards.md)

**Proposed role — read-only adviser.** Give Grok a narrow question about an
issue or a patch. Let it identify missing requirements, propose an order of
work or point to a likely defect. The local coordinator owns the queue and the
lead owns the merge. The [generic command adapters](cli.md) can run a local bridge.
A native Grok integration remains a proposal. No model API, tool capability or
local inference option is assumed.

## Where Grok fits

Here is one possible roster. Assign roles according to the permissions and
capabilities you can verify for each installation. The same harness can take
a different role on the next issue.

| Lane | Example assignment | Returns to the coordinator |
| --- | --- | --- |
| Claude | Review a change that spans several modules | Design risks and questions for the author |
| Codex | Implement a bounded change in its worktree | Candidate commit and test results |
| Cursor | Reproduce a reported behavior and prepare a targeted fix | Reproduction steps and a candidate commit |
| Copilot | Examine test coverage independently | Missing cases and expected outcomes |
| Kiro | Check a specific requirement against the supplied source | Evidence of a match or discrepancy |
| **Grok** | Triage an issue, suggest a sequence of jobs or review a selected diff | Structured recommendations for local verification |

A single issue rarely needs all six. Pick one writer and a reviewer with a
different perspective. Add another opinion only for a specific open question.

## Three jobs, one boundary

| Job | Input | What happens locally |
| --- | --- | --- |
| Triage | Sanitized problem statement and acceptance checks | Grok flags ambiguity and suggests a lane. The coordinator checks eligibility and assigns the issue. |
| Orchestration | A short list of jobs, dependencies and allowed roles | Grok suggests an order and identifies overlapping edits. The coordinator checks dependencies, capacity and leases before dispatch. |
| Code review | A permitted diff and the behavior it should implement | Grok reports a possible defect, supporting evidence and a way to reproduce it. A local reviewer tests the claim on the exact candidate. |

Start with one turn, no tools, no repository credentials and a short deadline.
An inline review needs no checkout access. If an adapter needs a working
directory, give it a dedicated read-only snapshot. Keep the lane disabled
until its restrictions and failure behavior have been tested.

## A local-to-cloud round trip

Local orchestration describes where decisions happen. A request to a hosted
model still crosses a data boundary. Keep external transfer off by default
and make the permitted content explicit for each issue.

1. **Prepare locally.** Bind a new request ID to the current attempt, base,
   candidate, input digest and deadline. Keep that mapping local. Select only
   the text needed to answer the question.
2. **Check disclosure.** Inspect the actual outgoing text, including filenames
   and context lines. Exclude private source, machine details, credentials,
   session history and unrelated logs. If the content cannot leave the
   machine, keep the task with an eligible local reviewer or a human.
3. **Send once.** If the destination and content are authorized, an adapter
   authenticates through the keychain and sends the approved excerpt. Disable
   automatic repository context, tool calls and unapproved retries. Use the
   same [admission checks](admission-and-guards.md) as any other lane.
4. **Receive locally.** Treat the reply as untrusted data. Check its size,
   structure, request ID, deadline and current assignment. Reject unexpected
   fields or actions. Never execute returned text or grant a suggested tool.
5. **Verify and hand off.** Reproduce findings locally, record the outcome on
   the issue and send confirmed work to the assigned writer. If the candidate
   changed, discard the old recommendation for merge purposes and review the
   new commit.

## Example — catch an off-by-one error

Imagine a follow-up to the [quick start](../README.md). The configuration now
says three retries, but the loop counts attempts. The following example is
synthetic. These JSON objects describe a possible exchange inside a Grok
bridge. The bridge would still need to implement the [CLI protocol](cli.md)
on its local side.

**Approved request**

```json
{
  "request_id": "retry-review-a",
  "job": "review",
  "requirement": "Allow three retries after the initial attempt.",
  "excerpt": "for attempt in range(3): try_once()",
  "question": "If try_once() always returns false, does the loop meet the requirement?"
}
```

**Advisory reply**

```json
{
  "request_id": "retry-review-a",
  "findings": [
    {
      "evidence": "range(3) produces three calls in total.",
      "risk": "The initial call leaves only two retries.",
      "check": "Use a failing test double and assert four calls."
    }
  ]
}
```

The lead can route that check to Copilot, then give a failing test to Codex
for a fix. The lead reruns the test and reviews the new diff. Grok's reply
alone cannot change the issue state, start a worker or approve a merge.

## Prove the lane before enabling it

| Trial | Expected outcome |
| --- | --- |
| Send the synthetic example to a local stub | A well-formed finding reaches review without creating a job. |
| Mark the same input local-only | No hosted request occurs, even if every local lane is busy. |
| Return an unknown request ID, an extra action or a late reply | Hold the response. Queue state and working files stay unchanged. |
| Expire the allowance during setup | The adapter sends no prompt. |
| Simulate a timeout after submission | Record an unknown outcome and reconcile it before retrying. |

Start with triage on public examples. Enable review of approved excerpts only
after checking both the outgoing payload and the local handling of replies.
