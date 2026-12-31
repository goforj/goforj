# Evaluation protocol

## Hand the app to a fresh agent for every ticket

The product manager owns the backlog. The engineer gets the current ticket, the released repository, its decision records and the guidance assigned to that run. Start a fresh session so the next engineer has to learn from what the previous one left behind. Keep the evaluator's checks and future requests private. Because this proposal is public, use unseen variations for scored runs and record what the agent could access.

An independent evaluator owns the acceptance tests and the simulated clock, mail, payment and partner services. Use deterministic fixtures so a failed delivery or a duplicate payment callback can be replayed.

For each ticket, the evaluator should follow the same release process.

1. Save the last accepted commit, database snapshot, fixture seed and clock time.
2. Apply the candidate's migrations to a copy of that database. Run the new checks and all prior obligations that still apply. When a requirement changes, record which old rule it supersedes and which existing customers keep the old behavior.
3. Record the first result, retries, assistance and cost. If the ticket exhausts its budget, keep the failure in the results. Document any human repair needed to continue.
4. Promote only a passing release. Carry its code, data and decision records into the next ticket. Never reset the product to an empty database to make a migration pass.

## Repeat maintenance tasks every 50 tickets

Start each trial from a disposable copy of the accepted release and database. Run each task in a separate session. Keep the resulting diff and measurements out of the product history. Repeat with independent agents and rotate unseen examples of equivalent scope. Choose the number of repetitions before scoring.

| Dimension | Example task | Evidence |
| --- | --- | --- |
| Comprehensibility | Explain where a booking becomes final and what stops a second clerk taking the site. | Score the explanation against observed behavior and cited code. Record files read, context tokens and elapsed time. |
| Locality | Change the cancellation cutoff for one rate plan. | Check the exact cutoff and unaffected plans. Count edited packages and independently maintained copies of the rule. |
| Extensibility | Add a notification channel or replace a storage driver. | Verify the new path and the old one. Identify existing callers that needed edits. |
| Stability | Retire a promotion while preserving existing quotes. | Check historic balances, refunds and unaffected bookings after migration. |
| Recoverability | Consolidate conflicting calculations, then change the policy again. | Compare the combined repair and follow-up costs with an unchanged branch receiving the same follow-up. |

Start a family when its prerequisites exist. Mark earlier checkpoints ineligible. Keep at least one family available from the first release, such as explaining the concurrent booking guarantee. Include removal, process extraction and failure diagnosis when the product supports them.

### Example of a matched change

At two checkpoints, ask for a different optional guest preference on the same staff form and export. Use the same fixture size, permissions, blank-value behavior and acceptance checks. Verify that old guests still load and that another operator cannot read the preference when tenancy exists. If the later release adds a mandatory consent flow, record the extra obligation and start a new comparison group. Keep results from the full production-sized snapshot separate from fixed-size trials.

Before seeing a solution, reviewers list the business capabilities the ticket must affect. Afterward, map the diff to those capabilities, explain any additional domains touched and resolve disagreements. A required audit entry is legitimate work. Editing three unrelated handlers because they each validate the same preference warrants investigation.

## Record each attempt

Retain the ticket and release IDs, starting commit and data snapshot, fixture and clock settings, model version, tool and guidance revisions, budget, verifier version and outcome. Preserve the patch and sanitized tool events. Keep credentials and private grading material out of the engineer's repository.

- Record input, cached and output tokens separately, elapsed time, retries, model spend and human repair minutes. Use a fixed price schedule for cross-season comparisons and keep actual spend separately.
- Count distinct files and packages read before the first implementation edit and over the whole session when tools expose that evidence. Count returned content separately from repeated reads. Mark missing telemetry as unknown. A file read does not prove comprehension.
- Split changed files and lines into handwritten production code, generated output, tests and migrations. Count production packages changed per ticket and record the business domains they span. Track reverted attempts as work even when they disappear from the final diff.
- Report first-attempt passes, eventual passes, timeouts, interventions and failures of prior obligations. Record data loss and tenant isolation failures individually. A repair cannot erase a failed attempt.

## Compare releases

For each task family, report the median and spread of total model cost per successful trial, including retries. Divide the later median by the first eligible nonzero median for that family. Report absolute values alongside ratios. Repeat for packages touched, context use and elapsed time. Keep human time separate. Show all-attempt spend divided by accepted changes as a second cost measure. If none pass, report the failures and spend with no ratio.

Show trial counts, success rates and uncertainty alongside each trend. Pair the same task variants across checkpoints. When comparing multiple histories, treat each independent history as the unit of replication. Repeated attempts on one checkout measure variation between sessions. They cannot establish how other histories would evolve.

Plot the measures by checkpoint without combining them into a health score. Investigate sustained increases against the actual patches and [decision history](architecture-and-guidance.md). A smaller diff that drops a required check is a failed change. A larger diff that removes a second source of policy may reduce costs later.
