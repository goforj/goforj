# Architectural decisions and agent guidance

## Turn failures into guidance

Suppose the site move changes the guest's balance because the booking screen and a worker both recalculate the stay at today's rate. Ask where the agreed price belongs, which operations may change it and which callers need the same decision. Record the reason for the fix in Outpost. Add a regression check that changes the rate between booking and relocation.

Test whether a short architectural rule helps a fresh engineer avoid the same mistake on a different ticket, such as honoring a quoted kayak rental. Keep campground policy in Outpost. Consider an Atlas skill when the decision recurs across domains. Consider a generator or library change when agents repeatedly have to implement the same mechanism.

Use the [Atlas evaluation protocol](../../maintainer/atlas-live-evaluations.md#treatment-ladder) for paired comparisons. Start with two copies of the same pre-change release. Give one the existing Atlas guidance and the other the same guidance plus one proposed rule. Hold the model, tools, budget, ticket and verifier fixed. Repeat with independent sessions and record the revisions and paired outcomes.

A replay measures the effect on one decision. To study cumulative effects, run separate product histories through the same ticket sequence with each guidance version frozen. Keep their databases and code independent. Reserve unseen tickets for evaluation so the guidance has to transfer beyond the failures that inspired it. Report these results separately from the [existing Atlas benchmark](../../maintainer/atlas-evaluation-benchmark.md).

## Trace a decision over its lifetime

When a choice affects several features, record the ticket, constraint, alternatives, chosen owner of the rule and the condition that would justify revisiting it. Link later reversals to the original decision. Track moves and renames so a package split does not erase its history.

For example, follow the code that calculates a guest's balance. Did it start by applying deposits, then acquire cancellation rules, tax calculations and reporting? Find the tickets that added those responsibilities. Compare the cost of later pricing changes with the [maintenance tasks](evaluation-protocol.md#repeat-maintenance-tasks-every-50-tickets). Check whether a caller can test a refund without starting unrelated services.

## Inspect structural changes

At each accepted release, save a snapshot from Go syntax and type information and the accepted Git diff. Pin the analysis tools, build settings and package classification. Keep generated wiring and tests in separate views. Start with the following observations.

| Signal | How to interpret it |
| --- | --- |
| Incoming and outgoing package imports, dependency depth and forbidden edges | Review new dependencies against recorded ownership decisions. Many callers of a stable library can be appropriate. |
| Functions, exported names, interface methods and branch complexity per package | Inspect outliers and their growth. Check whether unrelated business requests keep expanding the same API. |
| Packages that change together | For each pair, report shared tickets divided by tickets touching either package, plus the raw counts. Exclude mechanical rewrites from this view. |
| Repeated code and policy drift | Use similarity to find candidates. Confirm that the copies implement the same obligation before proposing a shared abstraction. |
| Churn, defects and reversals | Link fixes to the decision and release that introduced the behavior. Review frequently edited code alongside the volume of business requests it serves. |

A single package can hide many unrelated responsibilities. Conversely, a well-contained policy change can require several adapters. Check structural observations against task outcomes before diagnosing deterioration.

## Choose the smallest intervention that addresses the failure

| Repeated observation | Candidate intervention |
| --- | --- |
| An agent cannot find an existing capability. | Improve Atlas discovery and test whether agents reuse it. |
| Agents find the API but misread its contract. | Clarify the example or test an API improvement in the owning library. |
| Sessions lose the reason for an exception. | Record the business decision in Outpost. |
| Several domains face the same architectural tradeoff. | Try a skill that names the decision, its consequences and exceptions. |
| Agents repeatedly miss a mechanically checkable constraint. | Try a generator or automated check and measure false positives. |
| A failure is difficult to reproduce. | Improve runtime inspection or the fixture before changing guidance. |

## Compare approaches and recovery costs

Start with GoForj alone and the existing Atlas profiles. Then compare Atlas with added architectural guidance and with the same guidance plus automated enforcement. A separate idiomatic Go implementation can test the whole stack against a different development approach. Give it equivalent business fixtures, budgets and external checks. That comparison cannot isolate the effect of one generator or skill.

For narrower questions, vary one decision on matched branches. Compare direct calls with events for the same workflow, or an early shared abstraction with separate implementations. Hold delivery guarantees and failure handling constant. Test both the immediate change and later reversals.

Every 100 tickets, offer one history a fixed refactoring budget and keep a paired history on its usual maintenance schedule. Give both the same planned backlog, including scheduled maintenance. Count the extra work, verification and repairs against the intervention. Compare cumulative costs and regressions over the next 100 tickets. Report when savings recover the investment, or how much remains unrecovered. Preserve unsuccessful refactors in the results.
