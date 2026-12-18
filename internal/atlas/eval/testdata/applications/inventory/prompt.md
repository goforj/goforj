Build an inventory CLI in PROJECT_ROOT using the existing SQLite database. Follow the project's conventions. Store stock balances and movement history separately. A warehouse and SKU identify one balance. Leave the app ready to build and run.

- `forj stock:receive <reference> <warehouse> <sku> <quantity>` adds stock.
- `forj stock:transfer <reference> <from> <to> <sku> <quantity>` atomically moves stock. Reject insufficient stock, identical warehouses and non-positive quantities. All quantities are whole numbers.
- References are globally unique. Retrying an identical movement succeeds without changing stock again. Reusing a reference with different details must fail. Failed movements must leave no changes and must not consume their reference.
- `forj stock:list` writes only a JSON array to stdout, sorted by warehouse then SKU, with fields warehouse, sku and numeric quantity. Include balances reduced to zero. Return [] on an empty database.
- Use nonzero exits for invalid operations. Include focused tests and brief usage instructions. Work only in this project, test with disposable local data, and never contact external services.
