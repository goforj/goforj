# Software factory research proposal

**Can a fresh agent still make a small, correct change at ticket 1,000 for roughly what it cost at ticket 50?**

Two reservation systems can pass the same tests. In one, a new cancellation policy changes one rule. In the other, an engineer must find and reconcile separate calculations in checkout, refunds, reminders and reports. The difference becomes visible when the business changes its mind.

This experiment studies **architectural scalability**. As a product gains features and obligations, how much more work and risk does a comparable change involve? Measure that separately from the number of requests a server can handle.

[Outpost](outpost.md) supplies the business history. A campground that takes reservations by phone grows into a hospitality platform over ten simulated years. A fresh agent inherits the code, decisions and customer data for each ticket. The proposed 1,000-ticket run is a research target. No results are available yet.

## What would count as evidence?

| Hypothesis | What would cast doubt on it? |
| --- | --- |
| Reusable GoForj libraries and generators reduce variation between independent implementations. | Agents still duplicate the same business rules or spend the saved effort adapting generated code. |
| Explicit boundaries and decision records help a new engineer locate a change. | Agents read more unrelated code or keep changing the wrong owner of a rule. |
| Atlas guidance helps agents preserve those boundaries. | Gains disappear on unseen tickets or come at the cost of more regressions. |
| Periodic refactoring pays for itself. | Later changes save less work than the refactoring and its repairs consumed. |

Use the [evaluation protocol](evaluation-protocol.md) to measure comprehension, locality, extensibility, stability and recovery separately. Repeat equivalent maintenance tasks on disposable copies every 50 tickets. Compare their cost and correctness against earlier checkpoints. Use the [architecture and guidance plan](architecture-and-guidance.md) to investigate changes in those results and test proposed remedies.

## Run in stages

1. Prove that the evaluator can preserve a booking and detect a regression across releases with the pilot below.
2. Run 100 tickets to rehearse two checkpoints. Check that independent reviewers agree on task scope and that the measurements can be reproduced from saved records.
3. Before a longer run, publish the task families, budgets, comparison groups and the largest cost increase and correctness loss the team would accept. Choose tolerances from business needs and pilot variability. Exclude calibration runs from the scored comparison.
4. Extend to 1,000 tickets only when the evaluator can replay releases and account for failures. Report inconclusive results when the observed variation leaves room for both a useful improvement and meaningful harm.

## First pilot

Start with the [campground request](outpost.md#start-with-one-campground) and the [four booking changes](outpost.md#follow-a-booking-through-several-releases). Have a fresh agent take over at every step. Before scoring a run, deliberately introduce a double booking and a repriced stay in disposable copies. Confirm that the evaluator rejects each for the expected reason.

The pilot should leave a replayable release history, a cost record for every attempt and a record of which decisions, if any, made later changes expensive. Use that evidence to choose the first guidance experiment.
