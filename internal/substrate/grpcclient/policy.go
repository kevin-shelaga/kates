package grpcclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/kevin-shelaga/kates/internal/substrate"
	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	yamlv3 "go.yaml.in/yaml/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"sigs.k8s.io/yaml"
)

// singletonName is the name of every singleton subresource, such as an
// actor's egress policy or a scope's access policy (upstream
// internal/resources.SingletonName).
const singletonName = "default"

// failed is an error the client finds before or after a call, in kubectl
// ate's words.
func failed(format string, args ...any) error {
	return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf(format, args...)}
}

// manifestToJSON converts a YAML or JSON manifest to JSON, as kubectl ate's
// manifestToJSON does: it must hold exactly one document, counted the way
// the YAML spec counts them, so an empty document a trailing "---" opens is
// one too.
func manifestToJSON(data []byte) ([]byte, error) {
	dec := yamlv3.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&yamlv3.Node{}); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, failed("manifest is empty")
		}
		return nil, failed("invalid YAML: %v", err)
	}
	if err := dec.Decode(&yamlv3.Node{}); !errors.Is(err, io.EOF) {
		return nil, failed("manifest holds more than one document, expected one")
	}
	j, err := yaml.YAMLToJSON(data)
	if err != nil {
		return nil, failed("invalid YAML: %v", err)
	}
	if string(j) == "null" {
		return nil, failed("manifest is empty")
	}
	return j, nil
}

// parseManifest reads one protojson-shaped document into msg, strictly:
// unknown fields are an error.
func parseManifest(manifest, what string, msg proto.Message) error {
	js, err := manifestToJSON([]byte(manifest))
	if err != nil {
		return err
	}
	if err := protojson.Unmarshal(js, msg); err != nil {
		// Its positions are in the JSON the YAML became, not in the YAML.
		return failed("invalid %s: %s", what, jsonPosRE.ReplaceAllString(strings.TrimPrefix(err.Error(), "proto: "), ""))
	}
	return nil
}

// --- Egress policies: kubectl ate get/create/update/delete egress-policy.

// egressPolicyFromManifest parses an EgressPolicy manifest and fills its
// metadata as kubectl ate's overrideEgressPolicyMetadata does: an empty
// atespace or name defaults to the actor's atespace and "default", and
// either must otherwise match.
func egressPolicyFromManifest(manifest string, actor substrate.Ref) (*ateapi.EgressPolicy, error) {
	p := &ateapi.EgressPolicy{}
	if err := parseManifest(manifest, "EgressPolicy", p); err != nil {
		return nil, err
	}
	if p.Metadata == nil {
		p.Metadata = &ateapi.ResourceMetadata{}
	}
	if p.Metadata.Atespace == "" {
		p.Metadata.Atespace = actor.Atespace
	}
	if p.Metadata.Name == "" {
		p.Metadata.Name = singletonName
	}
	if p.Metadata.Atespace != actor.Atespace {
		return nil, failed("manifest metadata.atespace %q does not match the actor's atespace %q", p.Metadata.Atespace, actor.Atespace)
	}
	if p.Metadata.Name != singletonName {
		return nil, failed("manifest metadata.name %q must be %q", p.Metadata.Name, singletonName)
	}
	return p, nil
}

// requireActor settles a NotFound from an egress policy call, as kubectl
// ate's requireActor does: the server answers NotFound for a missing actor
// and for an actor without a policy alike, so it reads the actor. It
// returns nil when the actor exists, which means the policy is what is
// missing.
func (c *grpcClient) requireActor(ctx context.Context, actor substrate.Ref) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if _, err := c.api.GetActor(ctx, &ateapi.GetActorRequest{Actor: objRef(actor)}); err != nil {
		if status.Code(err) == codes.NotFound {
			return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %q in atespace %q not found", actor.Name, actor.Atespace)}
		}
		return mapErr(err)
	}
	return nil
}

// GetEgressPolicy reads an actor's egress policy as kubectl ate get
// egress-policy does, and renders it as Describe does. An actor without
// one is not an error: ok is false.
func (c *grpcClient) GetEgressPolicy(ctx context.Context, actor substrate.Ref) (string, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	p, err := c.api.GetActorEgressPolicy(cctx, &ateapi.GetActorEgressPolicyRequest{Actor: objRef(actor), Name: singletonName})
	cancel()
	if status.Code(err) == codes.NotFound {
		if err := c.requireActor(ctx, actor); err != nil {
			return "", false, err
		}
		return "", false, nil
	}
	if err != nil {
		return "", false, mapErr(err)
	}
	text, err := toYAML(substrate.KindEgressPolicy, p)
	return text, err == nil, err
}

// CreateEgressPolicy sends the request kubectl ate create egress-policy -f
// builds.
func (c *grpcClient) CreateEgressPolicy(ctx context.Context, actor substrate.Ref, manifest string) error {
	p, err := egressPolicyFromManifest(manifest, actor)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err = c.api.CreateActorEgressPolicy(ctx, &ateapi.CreateActorEgressPolicyRequest{Actor: objRef(actor), EgressPolicy: p})
	return mapErr(err)
}

// UpdateEgressPolicy sends the request kubectl ate update egress-policy -f
// builds: the manifest's metadata.uid and metadata.version are required,
// and checked before any call; the server rejects the update (ErrAborted)
// when they no longer match the stored policy.
func (c *grpcClient) UpdateEgressPolicy(ctx context.Context, actor substrate.Ref, manifest string) error {
	p, err := egressPolicyFromManifest(manifest, actor)
	if err != nil {
		return err
	}
	if p.GetMetadata().GetUid() == "" || p.GetMetadata().GetVersion() == 0 {
		return failed("manifest for actor %q in atespace %q lacks the metadata.uid and metadata.version preconditions its YAML shows", actor.Name, actor.Atespace)
	}
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	_, err = c.api.UpdateActorEgressPolicy(cctx, &ateapi.UpdateActorEgressPolicyRequest{Actor: objRef(actor), EgressPolicy: p})
	cancel()
	if status.Code(err) == codes.NotFound {
		if err := c.requireActor(ctx, actor); err != nil {
			return err
		}
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %q in atespace %q has no egress policy to update", actor.Name, actor.Atespace)}
	}
	return mapErr(err)
}

// DeleteEgressPolicy sends the request kubectl ate delete egress-policy
// builds without --uid or --version: no preconditions.
func (c *grpcClient) DeleteEgressPolicy(ctx context.Context, actor substrate.Ref) error {
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	_, err := c.api.DeleteActorEgressPolicy(cctx, &ateapi.DeleteActorEgressPolicyRequest{Actor: objRef(actor), Name: singletonName})
	cancel()
	if status.Code(err) == codes.NotFound {
		if err := c.requireActor(ctx, actor); err != nil {
			return err
		}
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("actor %q in atespace %q has no egress policy", actor.Name, actor.Atespace)}
	}
	return mapErr(err)
}

// --- Access policies: kubectl ate get/create/update/delete access-policy.

// scopeName is an access policy's scope in kubectl ate's words: "global",
// or `atespace "<name>"`.
func scopeName(atespace string) string {
	if atespace == "" {
		return "global"
	}
	return fmt.Sprintf("atespace %q", atespace)
}

// accessPolicyFromManifest parses an AccessPolicy manifest and checks its
// metadata as kubectl ate's loadAccessPolicyManifest does: its name is
// always "default" (filled in when left out) and its atespace always empty,
// whatever its scope.
func accessPolicyFromManifest(manifest string) (*ateapi.AccessPolicy, error) {
	p := &ateapi.AccessPolicy{}
	if err := parseManifest(manifest, "AccessPolicy", p); err != nil {
		return nil, err
	}
	if p.Metadata == nil {
		p.Metadata = &ateapi.ResourceMetadata{}
	}
	if p.Metadata.Name == "" {
		p.Metadata.Name = singletonName
	}
	if p.Metadata.Name != singletonName {
		return nil, failed("manifest metadata.name %q must be %q", p.Metadata.Name, singletonName)
	}
	if p.Metadata.Atespace != "" {
		return nil, failed("manifest metadata.atespace must be empty, got %q; the policy's scope is the one it was opened for", p.Metadata.Atespace)
	}
	return p, nil
}

// requireScope settles a NotFound from an access policy call, as kubectl
// ate's requireScope does: for an atespace it reads the atespace, and
// returns nil when it exists, which means the policy is what is missing.
func (c *grpcClient) requireScope(ctx context.Context, atespace string) error {
	if atespace == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if _, err := c.api.GetAtespace(ctx, &ateapi.GetAtespaceRequest{Atespace: &ateapi.ObjectRef{Name: atespace}}); err != nil {
		if status.Code(err) == codes.NotFound {
			return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("atespace %q not found", atespace)}
		}
		return mapErr(err)
	}
	return nil
}

// GetAccessPolicy reads an atespace's access policy, or the global one for
// "", as kubectl ate get access-policy -a/--global does. A scope without
// one is not an error: ok is false.
func (c *grpcClient) GetAccessPolicy(ctx context.Context, atespace string) (string, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	var p *ateapi.AccessPolicy
	var err error
	if atespace == "" {
		p, err = c.api.GetGlobalAccessPolicy(cctx, &ateapi.GetGlobalAccessPolicyRequest{Name: singletonName})
	} else {
		p, err = c.api.GetAtespaceAccessPolicy(cctx, &ateapi.GetAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: atespace}, Name: singletonName})
	}
	cancel()
	if status.Code(err) == codes.NotFound {
		if err := c.requireScope(ctx, atespace); err != nil {
			return "", false, err
		}
		return "", false, nil
	}
	if err != nil {
		return "", false, mapErr(err)
	}
	text, err := toYAML(substrate.KindAccessPolicy, p)
	return text, err == nil, err
}

// CreateAccessPolicy sends the request kubectl ate create access-policy -f
// builds for the scope.
func (c *grpcClient) CreateAccessPolicy(ctx context.Context, atespace, manifest string) error {
	p, err := accessPolicyFromManifest(manifest)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if atespace == "" {
		_, err = c.api.CreateGlobalAccessPolicy(ctx, &ateapi.CreateGlobalAccessPolicyRequest{AccessPolicy: p})
	} else {
		_, err = c.api.CreateAtespaceAccessPolicy(ctx, &ateapi.CreateAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: atespace}, AccessPolicy: p})
	}
	if status.Code(err) == codes.AlreadyExists {
		return failed("%s already has an access policy", scopeName(atespace))
	}
	return mapErr(err)
}

// UpdateAccessPolicy sends the request kubectl ate update access-policy -f
// builds: it replaces the whole policy, and the manifest's metadata.uid and
// metadata.version are required, and checked before any call.
func (c *grpcClient) UpdateAccessPolicy(ctx context.Context, atespace, manifest string) error {
	p, err := accessPolicyFromManifest(manifest)
	if err != nil {
		return err
	}
	if p.GetMetadata().GetUid() == "" || p.GetMetadata().GetVersion() == 0 {
		return failed("manifest for the %s access policy lacks the metadata.uid and metadata.version preconditions its YAML shows", scopeName(atespace))
	}
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	if atespace == "" {
		_, err = c.api.UpdateGlobalAccessPolicy(cctx, &ateapi.UpdateGlobalAccessPolicyRequest{AccessPolicy: p})
	} else {
		_, err = c.api.UpdateAtespaceAccessPolicy(cctx, &ateapi.UpdateAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: atespace}, AccessPolicy: p})
	}
	cancel()
	if status.Code(err) == codes.NotFound {
		if err := c.requireScope(ctx, atespace); err != nil {
			return err
		}
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("%s has no access policy to update", scopeName(atespace))}
	}
	return mapErr(err)
}

// DeleteAccessPolicy sends the request kubectl ate delete access-policy -a
// builds without --uid or --version. The global policy is refused without
// a call.
func (c *grpcClient) DeleteAccessPolicy(ctx context.Context, atespace string) error {
	if atespace == "" {
		return substrate.ErrGlobalAccessPolicy
	}
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	_, err := c.api.DeleteAtespaceAccessPolicy(cctx, &ateapi.DeleteAtespaceAccessPolicyRequest{Atespace: &ateapi.ObjectRef{Name: atespace}, Name: singletonName})
	cancel()
	if status.Code(err) == codes.NotFound {
		if err := c.requireScope(ctx, atespace); err != nil {
			return err
		}
		return &substrate.Error{Kind: substrate.ErrNotFound, Msg: fmt.Sprintf("%s has no access policy", scopeName(atespace))}
	}
	return mapErr(err)
}
