// Copyright 2026 The Agent Substrate Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
// Modified for kates.

// Package conn connects kates to the Agent Substrate control API the same way
// kubectl ate does: kubeconfig, ClusterTrustBundle trust roots, a bearer token
// and, unless an endpoint is given, a port-forward to the ate-api Service.
package conn

import (
	"fmt"
	"os"
)

// Options are the connection flags, with kubectl ate's meanings.
type Options struct {
	Kubeconfig string // path to the kubeconfig file; empty uses the default loading rules
	Context    string // kubeconfig context; empty uses the current context
	Endpoint   string // gRPC target; empty port-forwards to the ate-api Service
	TokenFile  string // bearer token file, "-" for stdin, empty to mint a ServiceAccount token
	Preview    bool   // send Ate-Preview-Allowed: true on every call, as kubectl ate --preview does
}

// Environment overrides, as in upstream internal/ateclient. The client runs
// outside the cluster and cannot discover a relocated or renamed install.
const (
	NamespaceEnv            = "ATE_NAMESPACE"
	APIServiceEnv           = "ATE_API_SERVICE_NAME"
	ClientServiceAccountEnv = "ATE_CLIENT_SERVICE_ACCOUNT"
)

// Canonical install layout (upstream internal/installdefaults).
const (
	defaultSystemNamespace      = "ate-system"
	defaultAPIServiceName       = "api"
	defaultClientServiceAccount = "ate-client"
)

// apiServicePort is the ate-api Service port that is port-forwarded.
const apiServicePort int32 = 443

// SystemNamespace is the namespace ate-api is expected to run in:
// $ATE_NAMESPACE, or ate-system.
func SystemNamespace() string { return systemNamespace() }

// systemNamespace is the namespace ate-api is expected to run in.
func systemNamespace() string {
	if ns := os.Getenv(NamespaceEnv); ns != "" {
		return ns
	}
	return defaultSystemNamespace
}

// apiServiceName is the Service that fronts ate-api.
func apiServiceName() string {
	if n := os.Getenv(APIServiceEnv); n != "" {
		return n
	}
	return defaultAPIServiceName
}

// clientServiceAccount is the ServiceAccount the default token is minted from.
func clientServiceAccount() string {
	if n := os.Getenv(ClientServiceAccountEnv); n != "" {
		return n
	}
	return defaultClientServiceAccount
}

// apiServerName is the in-cluster DNS name of the ate-api Service. It is both
// the name checked on ate-api's serving certificate and the audience of the
// minted bearer token.
func apiServerName() string {
	return fmt.Sprintf("%s.%s.svc", apiServiceName(), systemNamespace())
}

// fallbackPrincipal is the principal every client without a token file
// authenticates as.
func fallbackPrincipal() string {
	return fmt.Sprintf("system:serviceaccount:%s:%s", systemNamespace(), clientServiceAccount())
}

// identity describes, without revealing any token, who the session
// authenticates as.
func identity(tokenFile string) string {
	switch tokenFile {
	case "":
		return fallbackPrincipal() + " (shared)"
	case "-":
		return "stdin token"
	default:
		return "token-file " + tokenFile
	}
}
