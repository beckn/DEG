# O&M for energy resources: examples (Beckn 2.0 LTS)

A charge point operator (CPO) buys an annual maintenance contract (AMC) for its chargers from an O&M provider over beckn, then raises a fault against that contract and follows the ticket to closure. Both parties, and the network, hold the same record of the fault and its resolution.

The examples use the Beckn 2.0 LTS core (`beckn/protocol-specifications-v2`, tag `core-v2.0.0-lts`) and two attribute packs:

| Slot | Pack | `@type` |
|---|---|---|
| `resources[].resourceAttributes` | [`MaintenanceService/v1.0`](../../../specification/schema/MaintenanceService/v1.0/README.md) | `MaintenanceService` |
| `performance[].performanceAttributes` | [`MaintenanceTicket/v1.0`](../../../specification/schema/MaintenanceTicket/v1.0/README.md) | `MaintenanceTicket` |

Prices use `PriceSpecification/v2.1`, payment `Payment/v2.0` and support contacts `SupportInfo/v2.1`, as in [`../../ev-charging/v2`](../../ev-charging/v2).

## Flow

| Step | Files | What happens |
|---|---|---|
| Find a provider | `01_discover` -> `02_on_discover` | The CPO searches for O&M services covering OCPP 1.6J EV chargers within 25 km of Pune. GridCare returns an AMC and an on-call repair service. |
| Quote | `03_select` -> `04_on_select` | The CPO selects the AMC for 10 chargers (`coveredResourceIds`) and gets a quote: 1,80,000 INR plus 18% GST = 2,12,400 INR. |
| Terms | `05_init` -> `06_on_init` | GridCare adds an invoice link; payment is pending. |
| Contract | `07_confirm` -> `08_on_confirm` | The contract is `ACTIVE`. Its id is the `orderId` for later tickets. |
| Raise a fault | `09_support` -> `10_on_support` | Charger 01 sends an OCPP 1.6J StatusNotification `GroundFailure`. The CPO raises it with `descriptor.code: GROUND_FAULT`; GridCare opens ticket `OMT-2026-000184` with SLA deadlines. |
| Track | `11_on_status` | Unsolicited: the ticket is a `performance[]` entry, `IN_PROGRESS`, technician on site. |
| Close | `12_on_status` | Unsolicited: part replaced, ticket `CLOSED` with resolution and full history. |

## Conventions

- **Parties** are fictional: VoltPath Charging (CPO, BAP `cpo.voltpath.example.com`) and GridCare O&M Services (provider, BPP `om.gridcare.example.com`). `networkId` is `nfh.global/testnet-deg`.
- **Charger ids** use the UBC format `IND*<cpo>*<station>*<evse>*<connector>`.
- **One ticket, one `performance[]` entry** on the O&M contract, with `id` set to the ticket id and `commitmentIds` pointing at the AMC commitment. `performance[].status.code` is `ACTIVE` or `COMPLETED`; the ticket lifecycle is in `performanceAttributes.status`.
- **Fault category** goes in `support.descriptor.code` when raising, and in `fault.category` on the ticket.
- **messageIds**: each callback carries its request's `messageId`; unsolicited `on_status` messages have their own.
- `contract.id` is a UUID, as LTS declares it.

## Checks

Every file passes:

- `python3 scripts/ev-charging-lts/core-lint.py <core-v2.0.0-lts beckn.yaml> examples/om-maintenance/v2` (no undeclared core fields);
- JSON Schema validation of each message against its LTS action schema, and of each `@context` / `@type` object against its pack's `attributes.yaml`, as ONIX does.

## Open points

- LTS `Support` has no attributes slot, so the raw fault (resource id, OCPP code) travels in `support.descriptor` as text until the provider returns the structured ticket. See [beckn/DEG#505](https://github.com/beckn/DEG/issues/505).
- The discover filter uses nested RFC 9535 filters on arrays (`coveredResourceTypes[?(@ == 'EV_CHARGER')]`); it has not yet been run against the discovery service.
