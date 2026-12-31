# Outpost: How does a GoForj app age?

Status: Proposed experiment. This document describes the product and how to evaluate it. No trials have run.

A campground owner needs to know which sites are free this weekend. Years later, a resort operator needs to move hundreds of guests after a flood without losing deposits, changing agreed prices, or double-booking a site. Each agent that works on Outpost inherits the software and the promises made to those guests.

**How much does it cost an agent to make a correct change as the product ages?** Use Outpost to test whether GoForj's libraries, generators, and Atlas guidance help agents make architectural decisions that hold up as requirements change.

## Start with one campground

Give the first engineer this request.

> We run Pine Lake Campground. We have 24 tent sites, eight RV sites and two cabins. Right now we take bookings by phone and mark them on a paper map. I want to pick arrival and departure dates, see what's open on a map, and book a site for a guest. Guests can leave in the morning and someone else can arrive that afternoon. Sometimes two of us answer the phone at once.

Start with one GoForj Project, one app and a local database. Give the engineer a fictional site map and guest records. Let the engineer choose how to model availability. Verify the result through the staff interface and concurrent booking requests. Two clerks racing for the last cabin must get one confirmation between them.

Keep the first confirmed booking. Later releases must still explain who stayed where, when, and at what price once pricing exists.

## Let the business change

Each season represents a stretch of business history. Turn the milestones into individual requests, bug reports, reversals and support incidents. Advance a controlled clock between releases. Keep this roadmap and the future tickets outside the implementing agent's workspace.

| Season | What the business asks for | What to revisit later |
| --- | --- | --- |
| 1 | Add a reservation calendar, cancellations, check-in and checkout. | Do the map and calendar agree after a cancellation and rebooking? |
| 2 | Let guests book online. Add seasonal rates, deposits, refunds and email confirmations. | Can staff explain an old receipt after rates change? |
| 3 | Rent kayaks by the hour, sell firewood and assign cabin cleaning. | Can a guest cancel a rental and keep the campsite? |
| 4 | Sell Outpost to independent operators. Give each company its own properties, staff access, branding and subscription. | Does Pine Lake keep its history? Can another operator see it through search, exports or jobs? |
| 5 | Add group bookings, waitlists, gift cards and loyalty discounts. | What happens when one family in a group cancels? |
| 6 | Accept bookings from partners and issue gate passes. | What happens when a partner delivers the same booking twice or a cancellation arrives late? |
| 7 | Let a franchise acquire properties across time zones. Add consolidated reporting and accounting exports. | Can each property close its books for the correct local day? |
| 8 | Open a public API, support multiple currencies and retire an old pricing policy. | Can existing integrations and prepaid reservations finish under their original terms? |

Keep adding tickets until the history includes hundreds of changes. Include quiet weeks of small fixes. If every request adds a subsystem, the experiment confuses feature complexity with age.

## Follow a booking through several releases

Use concrete obligations to judge architectural choices. For example, introduce these tickets separately, with unrelated work between them.

1. A guest books site A for July 1 through checkout on July 8 at a promotional rate of $40 per night. Record a $100 deposit. The stay costs $280 before tax and the guest owes $180.
2. The promotion ends. New bookings cost $55 per night. Reopen the original booking and verify that its balance is still $180.
3. The guest moves to site B on July 4. Keep the agreed price and deposit. Site A becomes available on July 4. Site B is occupied for the last four nights. If B is already taken, the entire original stay must remain intact.
4. After the season, the owner combines sites A and B into one premium RV site. Sell only the new site for future stays. The historical occupancy report must still show three nights on A and four on B. The revenue report must count the $280 once.

Then introduce a flood during a busy weekend. Ask staff to close a section of the map, relocate guests where possible and list anyone still displaced. Interrupt the operation and retry it. Check that nobody loses a deposit, receives a duplicate relocation notice or gets assigned to a closed site.

## Hand the app to a fresh agent for every ticket

The product manager owns the backlog. The engineer gets the current ticket, the released repository, its decision records and the guidance assigned to that run. Start a fresh session so the next engineer has to learn from what the previous one left behind. Keep the evaluator's checks and future requests private. Because this proposal is public, use unseen variations for scored runs and record what the agent could access.

An independent evaluator owns the acceptance tests and the simulated clock, mail, payment and partner services. Use deterministic fixtures so a failed delivery or a duplicate payment callback can be replayed.

For each ticket, the evaluator should follow the same release process.

1. Save the last accepted commit, database snapshot, fixture seed and clock time.
2. Apply the candidate's migrations to a copy of that database. Run the new checks and all prior obligations that still apply. When a requirement changes, record which old rule it supersedes and which existing customers keep the old behavior.
3. Record the first result, retries, assistance and cost. If the ticket exhausts its budget, keep the failure in the results. Document any human repair needed to continue.
4. Promote only a passing release. Carry its code, data and decision records into the next ticket. Never reset the product to an empty database to make a migration pass.

## Measure the cost of change

Repeat comparable tasks across seasons. For example, add a new optional preference to the guest record, expose it on the staff form and include it in an export. Later, repeat that scope with a different preference. Agree on the checks and budget before each run. Report new obligations such as property permissions separately.

| Question | Evidence to retain per ticket |
| --- | --- |
| Did it work? | First-attempt result, regressions, migration failures, unauthorized access and unresolved tickets |
| What did it cost? | Tokens, elapsed time, model cost, retries and human repair time |
| How far did the change spread? | Packages touched, new dependencies between domains, duplicated rules and generated files counted separately |
| What did the next engineer inherit? | Decisions they could recover from the repository, conventions they missed and work they had to undo |

Plot median cost per accepted change for comparable tickets by season. Include failed attempts and repairs in each ticket's cost. Show completion rates, unresolved costs and sample sizes alongside the median so abandoned work stays visible. Review surprising changes against the diff. A change touching several packages can be the right way to preserve an existing contract.

## Turn failures into guidance

Suppose the site move changes the guest's balance because the booking screen and a worker both recalculate the stay at today's rate. Ask where the agreed price belongs, which operations may change it and which callers need the same decision. Record the reason for the fix in Outpost. Add a regression check that changes the rate between booking and relocation.

Test whether a short architectural rule helps a fresh engineer avoid the same mistake on a different ticket, such as honoring a quoted kayak rental. Keep campground policy in Outpost. Consider an Atlas skill when the decision recurs across domains. Consider a generator or library change when agents repeatedly have to implement the same mechanism.

Use the [Atlas evaluation protocol](../maintainer/atlas-live-evaluations.md#treatment-ladder) for paired comparisons. Start with two copies of the same pre-change release. Give one the existing Atlas guidance and the other the same guidance plus one proposed rule. Hold the model, tools, budget, ticket and verifier fixed. Repeat with independent sessions and record the revisions and paired outcomes.

A replay measures the effect on one decision. To study cumulative effects, run separate product histories through the same ticket sequence with each guidance version frozen. Keep their databases and code independent. Reserve unseen tickets for evaluation so the guidance has to transfer beyond the failures that inspired it. Report these results separately from the [existing Atlas benchmark](../maintainer/atlas-evaluation-benchmark.md).

## First pilot

Start with the campground request and the four booking changes above. Have a fresh agent take over at every step. Before scoring a run, deliberately introduce a double booking and a repriced stay in disposable copies. Confirm that the evaluator rejects each for the expected reason.

The pilot should leave a replayable release history, a cost record for every attempt and an account of the first decision that became expensive to change. Use that evidence to choose the first guidance experiment.
