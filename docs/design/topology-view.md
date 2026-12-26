# Topology View (Radar-style)

## Goal

Standalone **Topology** menu: Ingress → Service → Workload → Pod graph with filters, grouping, health colors, and a **Traffic** mode.

## Scope (C)

- Nav: Observe → Topology (`/topology`)
- Canvas: pan/zoom, group by `app` label or namespace
- Filters: resource kinds with counts
- Node click → existing detail routes
- Traffic: one-minute Service totals from Prometheus by namespace and name. Missing samples return null. Only Showcase simulates traffic.

## API

- `GET /api/v1/topology?namespace=&groupBy=app|namespace&kinds=`
- `GET /api/v1/topology/traffic?namespace=` → Service totals per edge (`rps` or null, `mode`) and `sampledAt`

## Service diagnostics

Open `/topology/service/:namespace/:name` from the service list, service detail or topology. The return link carries the service namespace. The topology page accepts it only if it appears in the current namespace list.

```http
GET /api/v1/topology/service?clusterId=cluster-id-a&namespace=default&service=orders
```

The handler authorizes the explicit cluster and namespace, then reads the Service and lists same-namespace Ingress, HTTPRoute, EndpointSlice, matching Pods and NetworkPolicy. Each source has an availability state. A missing optional API does not prevent the other checks.

- Compare ingress references with TCP Service ports. For HTTPRoute, look for a parent with current Accepted and ResolvedRefs conditions. Report zero-weight backends separately.
- Match each Service port to slice ports by name and protocol. Resolve named container ports on regular containers and restartable sidecars. Check Pod UID and available addresses before linking. For selectorless Services use the manually managed slice ports.
- Report readiness, termination, mismatches and unknowns separately. Selected NetworkPolicies are candidates for review. Their presence cannot establish the verdict on a particular connection.
- Hubble samples require cluster-wide access, a cluster-bound Prometheus source and explicit destination namespace and Pod labels. Five-minute inbound rates may include other Services or direct traffic to the same Pods. Drop reasons may overlap verdict counts.
- See [the response schema](../../api/v1/openapi.yaml) for sample limits and fields. The report is a read-only snapshot. Confirm reachability from the original caller separately.

## Stack

- Backend: client-go typed lists + ownerReferences / selector / ingress backends
- Frontend: `@xyflow/react` + dagre layout

## Non-goals (later)

- Argo Rollouts / full mesh (Istio) topology
- Live packet capture
