package service

import _ "embed"

//go:embed provisionmanifests/calico-v3.29.2.yaml
var calicoManifest string

//go:embed provisionmanifests/flannel-v0.26.4.yaml
var flannelManifest string

//go:embed provisionmanifests/metrics-server-v0.7.2.yaml
var metricsServerManifest string

//go:embed provisionmanifests/local-path-v0.0.30.yaml
var localPathManifest string

//go:embed provisionmanifests/ingress-nginx-v1.12.0.yaml
var ingressNginxManifest string
