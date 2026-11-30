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

package conn

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// PreviewHeader is the request header that allows the use of preview
// features enabled on the server (upstream internal/preview.Header).
const PreviewHeader = "Ate-Preview-Allowed"

// previewDialOptions add PreviewHeader: true to every unary and streaming
// call, as kubectl ate --preview does by appending it to the outgoing
// context of the command (cmd/kubectl-ate/internal/cmd/root.go) and as
// upstream preview.DialOptionsWithOptIn does for a connection.
func previewDialOptions() []grpc.DialOption {
	return []grpc.DialOption{
		grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			return invoker(withPreview(ctx), method, req, reply, cc, opts...)
		}),
		grpc.WithChainStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
			return streamer(withPreview(ctx), desc, cc, method, opts...)
		}),
	}
}

func withPreview(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, PreviewHeader, "true")
}
