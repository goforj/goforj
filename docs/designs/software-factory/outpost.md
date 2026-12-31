# Outpost, a campground that grows into a hospitality platform

A campground owner needs to know which sites are free this weekend. Years later, a resort operator needs to move hundreds of guests after a flood without losing deposits, changing agreed prices, or double-booking a site. Each agent that works on Outpost inherits the software and the promises made to those guests.

## Start with one campground

Give the first engineer this request.

> We run Pine Lake Campground. We have 24 tent sites, eight RV sites and two cabins. Right now we take bookings by phone and mark them on a paper map. I want to pick arrival and departure dates, see what's open on a map, and book a site for a guest. Guests can leave in the morning and someone else can arrive that afternoon. Sometimes two of us answer the phone at once.

Start with one GoForj Project, one app and a local database. Give the engineer a fictional site map and guest records. Let the engineer choose how to model availability. Verify the result through the staff interface and concurrent booking requests. Two clerks racing for the last cabin must get one confirmation between them.

Keep the first confirmed booking. Later releases must still explain who stayed where and when. Once bookings have prices, preserve the agreed amount as well.

## Let the business change

Plan for ten simulated years. Each season covers one year. Turn the milestones into individual requests, bug reports, reversals and support incidents. Advance a controlled clock between releases. Keep this roadmap and the future tickets outside the implementing agent's workspace.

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
| 9 | A competitor launches instant rebooking. Ship it before the holiday rush, then roll it back for operators with negotiated contracts. | Can staff reverse the rollout without losing bookings made under the new policy? |
| 10 | A payment provider shuts down. Reconcile a decade of deposits and refunds while moving active accounts to a replacement. | Can a clerk trace a disputed charge through both providers without charging the guest again? |

Aim for 1,000 tickets across ten years. Include quiet weeks of small fixes. If every request adds a subsystem, the experiment confuses feature complexity with age.

## Follow a booking through several releases

Use concrete obligations to judge architectural choices. For example, introduce these tickets separately, with unrelated work between them.

1. A guest books site A for July 1 through checkout on July 8 at a promotional rate of $40 per night. Record a $100 deposit. The stay costs $280 before tax and the guest owes $180.
2. The promotion ends. New bookings cost $55 per night. Reopen the original booking and verify that its balance is still $180.
3. The guest moves to site B on July 4. Keep the agreed price and deposit. Site A becomes available on July 4. Site B is occupied for the last four nights. If B is already taken, the entire original stay must remain intact.
4. After the season, the owner combines sites A and B into one premium RV site. Sell only the new site for future stays. The historical occupancy report must still show three nights on A and four on B. The revenue report must count the $280 once.

Then introduce a flood during a busy weekend. Ask staff to close a section of the map, relocate guests where possible and list anyone still displaced. Interrupt the operation and retry it. Check that nobody loses a deposit, receives a duplicate relocation notice or gets assigned to a closed site.

## Plan the backlog

Use these targets to vary the work over the whole history. Assign one primary category per ticket before implementation. A defect that emerges during a run also counts against the release that introduced it. Record unplanned repairs separately so the comparison histories still receive the same scheduled requests.

| Primary reason for a ticket | Target share | Example |
| --- | ---: | --- |
| New capability | 30% | Offer a waitlist for sold-out weekends. |
| Enhancement | 20% | Let families request adjacent sites. |
| Defect | 15% | Fix a one-day shift in a stay that spans a clock change. |
| Changed business rule | 10% | Grandfather group deposits under an earlier contract. |
| Refactoring | 10% | Consolidate conflicting refund calculations without changing receipts. |
| Performance | 5% | Keep the map responsive when a franchise imports 47 properties. |
| Infrastructure or dependency change | 5% | Move reminders to a separately supervised worker. |
| Removal | 5% | Retire a discount code while preserving old invoices. |

Give the people who request changes different priorities. The front desk wants to move a guest in seconds. Finance needs to reconstruct every adjustment. A franchise manager wants to set rates across properties but must never see another company's bookings. Write tickets in their words and specify the observable outcome. Leave package layout, storage choices and service boundaries to the engineer.

Release small batches against a calendar of peak weekends, quiet months and financial close dates. Save the business reason, affected capabilities, promises that must survive, acceptance examples and superseded rules with each ticket. Keep the examples used for independent grading private. The [evaluation protocol](evaluation-protocol.md) defines what carries into the next release.
