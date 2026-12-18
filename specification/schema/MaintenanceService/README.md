# MaintenanceService

> **Canonical IRI:** [`https://schema.nfh.global/MaintenanceService`](https://schema.nfh.global/MaintenanceService)
> **Tags:** `maintenance, o-and-m, amc, energy-resource, ocpp, energy, beckn`
> **Namespace:** `https://schema.nfh.global/`
> Part of the [DEG Schema](../../README.md)

---

**Operations and maintenance (O&M) service attributes** attached to `Resource.resourceAttributes` in a Beckn catalog. Lets a resource owner, such as a charge point operator (CPO), discover and contract an O&M provider: service types (AMC, preventive, corrective), covered resources and protocols, response and restore SLAs by severity, coverage area and fault detection policy.

Faults raised under a confirmed O&M contract are carried by [`MaintenanceTicket`](../MaintenanceTicket/README.md).

## Versions

| Version | attributes.yaml | context.jsonld | vocab.jsonld | README |
|---------|----------------|----------------|--------------|--------|
| **v1.0** | [attributes.yaml](./v1.0/attributes.yaml) | [context.jsonld](./v1.0/context.jsonld) | [vocab.jsonld](./v1.0/vocab.jsonld) | [README](./v1.0/README.md) |

## Properties (latest: v1.0)

| Property | Type | Required | Description |
|----------|------|:--------:|-------------|
| `serviceTypes` | `array<string>` (enum) | yes | `AMC`, `PREVENTIVE`, `CORRECTIVE`. |
| `coveredResourceTypes` | `array<string>` | yes | EnergyResource `type` values covered, e.g. `EV_CHARGER`. |
| `sla` | `array<object>` | yes | `{severity, responseTime, restoreTime}` per fault severity (ISO 8601 durations). |
| `coveredResourceIds` | `array<string>` | | Owner's resources covered, set on a contract's commitment (not in catalogs). |
| `supportedProtocols` | `array<string>` (enum) | | `OCPP_1.6`, `OCPP_2.0.1`, `OCPP_2.1`, `Other`. |
| `coverageArea` | `array<Location>` | | Areas with on-site service (Beckn `Location`). |
| `faultDetection` | `object` | | Signals watched, OCPP heartbeat interval and missed heartbeats that raise an `OFFLINE` fault. |
| `preventiveVisitsPerYear` | `integer` | | Scheduled visits per resource per year. |
| `sparesPolicy` | `string` (enum) | | `INCLUDED`, `EXCLUDED`, `AT_COST`. |
| `accreditations` | `array<IdRef>` | | Authorisations such as OEM authorised service partner. |

## Linked Data

| Resource | URL |
|----------|-----|
| Canonical IRI | `https://schema.nfh.global/MaintenanceService` |
| JSON Schema (latest) | `https://schema.nfh.global/MaintenanceService/v1.0` |
| context.jsonld (latest) | `https://schema.nfh.global/MaintenanceService/v1.0/context.jsonld` |
| vocab.jsonld (latest) | `https://schema.nfh.global/MaintenanceService/v1.0/vocab.jsonld` |
