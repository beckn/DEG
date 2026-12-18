# MaintenanceService v1.0

**Schema ID:** `https://schema.nfh.global/MaintenanceService/v1.0`
**Attach to:** `Resource.resourceAttributes` (`@type: MaintenanceService`)
**Status:** Draft

---

## Overview

An O&M provider lists each service it sells as a catalog `Resource` with these attributes; price and term go in the `Offer` (`considerations`, `validity`). A resource owner discovers the service, then buys it with `select` / `init` / `confirm`. The confirmed contract is the one that later tickets ([`MaintenanceTicket/v1.0`](../../MaintenanceTicket/v1.0/README.md)) are raised against.

The schema is brand-agnostic: it describes what is covered (resource types, protocols) and how fast faults are handled, not any vendor's hardware.

## Files

| File | Description |
|------|-------------|
| [`attributes.yaml`](./attributes.yaml) | OpenAPI 3.1.1 schema |
| [`context.jsonld`](./context.jsonld) | JSON-LD 1.1 context |
| [`vocab.jsonld`](./vocab.jsonld) | RDF vocabulary |
| [`examples/schema/`](./examples/schema/) | Example instance |

## Attributes

| Field | Type | Required | Description |
|-------|------|:--------:|-------------|
| `serviceTypes` | enum[] | yes | `AMC` (annual contract: scheduled and breakdown work), `PREVENTIVE` (scheduled visits), `CORRECTIVE` (fault repair). |
| `coveredResourceTypes` | string[] | yes | EnergyResource `type` values, e.g. `EV_CHARGER`, `SOLAR_PV`, `BESS`. |
| `sla[]` | object[] | yes | One entry per severity: `severity` (`CRITICAL`, `MAJOR`, `MINOR`), `responseTime`, `restoreTime` as ISO 8601 durations, measured from ticket raise. |
| `coveredResourceIds` | string[] | | Resources covered by a contract. Set on the commitment from `select` onwards, not in catalogs. |
| `supportedProtocols` | enum[] | | `OCPP_1.6`, `OCPP_2.0.1`, `OCPP_2.1`, `Other` (same values as EnergyResourceEVCharger `controlProtocol`). |
| `coverageArea` | Location[] | | Areas with on-site service; reuses Beckn `Location/v2.0`. |
| `faultDetection` | object | | `sources` (`HEARTBEAT_MISSED`, `STATUS_NOTIFICATION`, `NOTIFY_EVENT`, `MANUAL`), `heartbeatInterval` (e.g. `PT5M`), `missedHeartbeatsForFault`. |
| `preventiveVisitsPerYear` | integer | | Scheduled visits per resource per year. |
| `sparesPolicy` | enum | | `INCLUDED`, `EXCLUDED`, `AT_COST`. |
| `accreditations` | IdRef[] | | Reuses `IdRef/v1.0`, e.g. OEM authorised service partner. |

## Example

See [`examples/schema/amc-ev-charger-service.json`](./examples/schema/amc-ev-charger-service.json): an AMC for OCPP 1.6J and 2.0.1 chargers in Pune, 2 h response and 24 h restore for critical faults, offline after three missed 5-minute heartbeats.
