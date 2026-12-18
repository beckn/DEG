# MaintenanceTicket

> **Canonical IRI:** [`https://schema.nfh.global/MaintenanceTicket`](https://schema.nfh.global/MaintenanceTicket)
> **Tags:** `maintenance, o-and-m, ticket, fault, ocpp, energy, beckn`
> **Namespace:** `https://schema.nfh.global/`
> Part of the [DEG Schema](../../README.md)

---

**Maintenance ticket attributes** attached to `Contract.performance[].performanceAttributes` under an O&M contract (see [`MaintenanceService`](../MaintenanceService/README.md)). Records a fault on an energy resource from detection to closure, so the resource owner, the O&M provider and the network hold the same record. The ticket is raised with `support` / `on_support` and its progress is sent in `on_status` / `on_update`.

## Versions

| Version | attributes.yaml | context.jsonld | vocab.jsonld | README |
|---------|----------------|----------------|--------------|--------|
| **v1.0** | [attributes.yaml](./v1.0/attributes.yaml) | [context.jsonld](./v1.0/context.jsonld) | [vocab.jsonld](./v1.0/vocab.jsonld) | [README](./v1.0/README.md) |

## Properties (latest: v1.0)

| Property | Type | Required | Description |
|----------|------|:--------:|-------------|
| `ticketId` | `string` | yes | Ticket id shared on the network, set by the O&M provider. |
| `resourceId` | `string` | yes | Faulty resource. EV chargers use UBC `IND*<cpo>*<station>*<evse>*<connector>`. |
| `fault` | `object` | yes | `category`, `severity`, `source`, `detectedAt`, plus raw OCPP data (`protocol`, `rawCode`, `vendorErrorCode`, `evseId`, `connectorId`, `lastHeartbeatAt`). |
| `status` | `string` (enum) | yes | `OPEN`, `ACKNOWLEDGED`, `IN_PROGRESS`, `ON_HOLD`, `RESOLVED`, `CLOSED`, `CANCELLED`. |
| `raisedAt` | `date-time` | yes | When the ticket was raised. |
| `resourceType` | `string` | | EnergyResource `type`, e.g. `EV_CHARGER`. |
| `externalTicketRef` | `object` | | `{system, id, url}` in the provider's own ticketing system (Zoho Desk, Azure DevOps, ...). |
| `slaDue` | `object` | | `respondBy`, `restoreBy` from the contract SLA. |
| `acknowledgedAt`, `resolvedAt`, `closedAt` | `date-time` | | Lifecycle timestamps. |
| `resolution` | `object` | | `action`, `rootCause`, `partsReplaced`, `notes`. |
| `history` | `array<object>` | | `{status, at, note}` status changes in order. |
| `telemetry` | `BecknTimeSeries` | | Readings around the fault. |

## Linked Data

| Resource | URL |
|----------|-----|
| Canonical IRI | `https://schema.nfh.global/MaintenanceTicket` |
| JSON Schema (latest) | `https://schema.nfh.global/MaintenanceTicket/v1.0` |
| context.jsonld (latest) | `https://schema.nfh.global/MaintenanceTicket/v1.0/context.jsonld` |
| vocab.jsonld (latest) | `https://schema.nfh.global/MaintenanceTicket/v1.0/vocab.jsonld` |
