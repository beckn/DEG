# MaintenanceTicket v1.0

**Schema ID:** `https://schema.nfh.global/MaintenanceTicket/v1.0`
**Attach to:** `Contract.performance[].performanceAttributes` (`@type: MaintenanceTicket`)
**Status:** Draft

---

## Overview

A ticket is one `performance[]` entry on the O&M contract (see [`MaintenanceService/v1.0`](../../MaintenanceService/v1.0/README.md)):

1. `support` (resource owner): raise a fault against the contract (`support.orderId`), with `descriptor.code` set to the `faultCategory`.
2. `on_support` (O&M provider): acknowledge, with the ticket id in `descriptor`.
3. `on_status` / `on_update` (O&M provider): the contract with the ticket in `performance[]`, sent at each status change until `CLOSED`.

The ticket carries a reference to the provider's own ticketing system (`externalTicketRef`), not the ticketing system itself.

## Files

| File | Description |
|------|-------------|
| [`attributes.yaml`](./attributes.yaml) | OpenAPI 3.1.1 schema |
| [`context.jsonld`](./context.jsonld) | JSON-LD 1.1 context |
| [`vocab.jsonld`](./vocab.jsonld) | RDF vocabulary |
| [`examples/schema/`](./examples/schema/) | Example instances |

## Attributes

| Field | Type | Required | Description |
|-------|------|:--------:|-------------|
| `ticketId` | string | yes | Ticket id shared on the network, set by the O&M provider. |
| `resourceId` | string | yes | Faulty resource. EV chargers: UBC `IND*<cpo>*<station>*<evse>*<connector>`. |
| `fault.category` | enum or `x-` | yes | Normalised category, see the mapping below. |
| `fault.severity` | enum | yes | `CRITICAL` (no service), `MAJOR` (reduced service), `MINOR` (no loss of service). |
| `fault.source` | enum | yes | `HEARTBEAT_MISSED`, `STATUS_NOTIFICATION`, `NOTIFY_EVENT`, `MANUAL`. |
| `fault.detectedAt` | date-time | yes | Device time where available. |
| `fault.protocol`, `rawCode`, `vendorErrorCode`, `evseId`, `connectorId`, `lastHeartbeatAt` | | | Fault as the device reported it. |
| `status` | enum | yes | `OPEN`, `ACKNOWLEDGED`, `IN_PROGRESS`, `ON_HOLD`, `RESOLVED`, `CLOSED`, `CANCELLED`. |
| `raisedAt` | date-time | yes | When the ticket was raised. |
| `acknowledgedAt`, `resolvedAt`, `closedAt` | date-time | | Lifecycle timestamps. |
| `resourceType` | string | | EnergyResource `type`, e.g. `EV_CHARGER`. |
| `externalTicketRef` | object | | `system`, `id`, `url` in the provider's ticketing system. |
| `slaDue` | object | | `respondBy`, `restoreBy`, from the contract SLA for this severity. |
| `resolution` | object | | `action` (`REMOTE_RESET`, `REMOTE_CONFIGURATION`, `FIRMWARE_UPDATE`, `ON_SITE_REPAIR`, `PART_REPLACED`, `NO_FAULT_FOUND`, `OTHER`), `rootCause`, `partsReplaced`, `notes`. |
| `history[]` | object[] | | `status`, `at`, `note` for each status change. |
| `telemetry` | BecknTimeSeries | | Readings around the fault; reuses `BecknTimeSeries/v1.0`. |

## Fault categories

`fault.category` is one of the values below, or a network or provider extension matching `^x-[a-z0-9]+(-[a-z0-9]+)*$` (e.g. `x-cable-theft`). Keep the device's own code in `fault.rawCode`.

| `faultCategory` | OCPP 1.6J `ChargePointErrorCode` | OCPP 2.0.1 `NotifyEvent` component (examples) |
|---|---|---|
| `OFFLINE` | (no Heartbeat within the agreed window) | (no Heartbeat within the agreed window) |
| `CONNECTOR_LOCK` | `ConnectorLockFailure` | `ConnectorPlugRetentionLock` |
| `EV_COMMUNICATION` | `EVCommunicationError` | `ConnectedEV` |
| `GROUND_FAULT` | `GroundFailure` | `RCD` |
| `OVER_CURRENT` | `OverCurrentFailure` | `OverCurrentProtection` |
| `OVER_VOLTAGE` | `OverVoltage` | |
| `UNDER_VOLTAGE` | `UnderVoltage` | |
| `OVER_TEMPERATURE` | `HighTemperature` | |
| `POWER_METER` | `PowerMeterFailure` | |
| `POWER_SWITCH` | `PowerSwitchFailure` | `PowerContactor` |
| `POWER_MODULE` | | `AcDcConverter` |
| `READER` | `ReaderFailure` | `TokenReader` |
| `DISPLAY` | | `Display` |
| `COMMUNICATION` | `WeakSignal` | |
| `RESET_FAILURE` | `ResetFailure` | |
| `LOCAL_LIST_CONFLICT` | `LocalListConflict` | |
| `INTERNAL_ERROR` | `InternalError` | |
| `PHYSICAL_DAMAGE` | | (reported manually) |
| `OTHER` | `OtherError` | |

`NoError` in a 1.6J StatusNotification clears a fault and does not raise a ticket.

## Examples

- [`ticket-open-heartbeat-missed.json`](./examples/schema/ticket-open-heartbeat-missed.json): an OCPP 1.6J charger stops sending heartbeats and an `OFFLINE` ticket opens.
- [`ticket-resolved-ground-failure.json`](./examples/schema/ticket-resolved-ground-failure.json): a `GroundFailure` StatusNotification, fixed by a part replacement and closed, with the full history and connector temperature readings.
