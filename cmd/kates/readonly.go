package main

import (
	"context"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// readOnlyClient is a Client that refuses every change (suspend, resume,
// revert, edit, create, update and delete, policies included) without
// calling the server: --readonly is enforced below the UI as well as by it.
// Every other method is the wrapped client's.
type readOnlyClient struct{ substrate.Client }

// readOnly wraps c so it can make no change.
func readOnly(c substrate.Client) substrate.Client { return readOnlyClient{c} }

func errReadOnly() error { return &substrate.Error{Kind: substrate.ErrOther, Msg: "read-only mode"} }

func (readOnlyClient) SuspendActor(context.Context, substrate.Ref, substrate.SuspendMode) error {
	return errReadOnly()
}
func (readOnlyClient) ResumeActor(context.Context, substrate.Ref) error { return errReadOnly() }
func (readOnlyClient) RevertActor(context.Context, substrate.Ref) error { return errReadOnly() }
func (readOnlyClient) UpdateActor(context.Context, substrate.Ref, string) error {
	return errReadOnly()
}
func (readOnlyClient) CreateActor(context.Context, substrate.NewActor) error { return errReadOnly() }
func (readOnlyClient) DeleteActor(context.Context, substrate.Ref) error      { return errReadOnly() }
func (readOnlyClient) CreateTemplate(context.Context, string) (substrate.Ref, error) {
	return substrate.Ref{}, errReadOnly()
}
func (readOnlyClient) DeleteTemplate(context.Context, substrate.Ref) error { return errReadOnly() }
func (readOnlyClient) CreateAtespace(context.Context, string) error        { return errReadOnly() }
func (readOnlyClient) DeleteAtespace(context.Context, string) error        { return errReadOnly() }
func (readOnlyClient) CreateTag(context.Context, substrate.NewTag) error   { return errReadOnly() }
func (readOnlyClient) SetTagPublished(context.Context, substrate.Ref, bool) error {
	return errReadOnly()
}
func (readOnlyClient) DeleteTag(context.Context, substrate.Ref) error { return errReadOnly() }
func (readOnlyClient) CreateEgressPolicy(context.Context, substrate.Ref, string) error {
	return errReadOnly()
}
func (readOnlyClient) UpdateEgressPolicy(context.Context, substrate.Ref, string) error {
	return errReadOnly()
}
func (readOnlyClient) DeleteEgressPolicy(context.Context, substrate.Ref) error { return errReadOnly() }
func (readOnlyClient) CreateAccessPolicy(context.Context, string, string) error {
	return errReadOnly()
}
func (readOnlyClient) UpdateAccessPolicy(context.Context, string, string) error {
	return errReadOnly()
}
func (readOnlyClient) DeleteAccessPolicy(context.Context, string) error { return errReadOnly() }

// readOnlyPortForwarder refuses every port forward without touching the
// cluster: connecting through the router resumes a suspended actor
// (kubectl ate proxy actor's help), and starting one creates a
// PodCertificateRequest.
type readOnlyPortForwarder struct{}

// readOnlyForwarder is f refusing every forward; nil stays nil.
func readOnlyForwarder(f substrate.PortForwarder) substrate.PortForwarder {
	if f == nil {
		return nil
	}
	return readOnlyPortForwarder{}
}

func (readOnlyPortForwarder) Forward(context.Context, substrate.Ref, string, substrate.PortMapping) (substrate.Tunnel, error) {
	return nil, errReadOnly()
}

// readOnlyPoolSource is a PoolSource that refuses every change without
// calling the cluster. Listing and describing are the wrapped
// source's.
type readOnlyPoolSource struct{ substrate.PoolSource }

// readOnlyPools wraps p so it can add or remove no worker; nil stays nil.
func readOnlyPools(p substrate.PoolSource) substrate.PoolSource {
	if p == nil {
		return nil
	}
	return readOnlyPoolSource{p}
}

func (readOnlyPoolSource) ScalePool(context.Context, string, string, int32, int32) error {
	return errReadOnly()
}

func (readOnlyPoolSource) RemoveWorker(context.Context, string, string, string, int32) error {
	return errReadOnly()
}

func (readOnlyPoolSource) ScaleDownPool(context.Context, string, string, int32, []string) error {
	return errReadOnly()
}

func (readOnlyPoolSource) SetPoolResources(context.Context, string, string, substrate.Compute, substrate.Compute) error {
	return errReadOnly()
}
