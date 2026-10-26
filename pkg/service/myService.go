// Copyright (c) 2023 AccelByte Inc. All Rights Reserved.
// This is licensed software from AccelByte Inc, for limitations
// and restrictions contact your company contract manager.

package service

import (
	"context"
	"fmt"
	"log/slog"

	"extend-custom-guild-service/pkg/observability"
	pb "extend-custom-guild-service/pkg/pb"
	"extend-custom-guild-service/pkg/storage"

	"github.com/AccelByte/accelbyte-go-sdk/services-api/pkg/repository"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type MyServiceServerImpl struct {
	pb.UnimplementedServiceServer
	tokenRepo   repository.TokenRepository
	configRepo  repository.ConfigRepository
	refreshRepo repository.RefreshTokenRepository
	storage     storage.Storage
}

func NewMyServiceServer(
	tokenRepo repository.TokenRepository,
	configRepo repository.ConfigRepository,
	refreshRepo repository.RefreshTokenRepository,
	storage storage.Storage,
) *MyServiceServerImpl {
	return &MyServiceServerImpl{
		tokenRepo:   tokenRepo,
		configRepo:  configRepo,
		refreshRepo: refreshRepo,
		storage:     storage,
	}
}

func (g MyServiceServerImpl) CreateOrUpdateGuildProgress(
	ctx context.Context, req *pb.CreateOrUpdateGuildProgressRequest,
) (*pb.CreateOrUpdateGuildProgressResponse, error) {
	// Annotate the otelgrpc SERVER span with what instrumentation cannot know.
	observability.SpanFromContext(ctx).SetAttributes(
		attribute.String(observability.AttrAGSNamespace, req.GetNamespace()),
	)

	// Rule 4: [package.]Type.Method, proto method name, identical across languages.
	ctx, span := observability.StartSpan(ctx, "GuildService.CreateOrUpdateGuildProgress")
	defer span.End()

	guildID := req.GetGuildProgress().GetGuildId()
	span.SetAttributes(
		attribute.String(observability.AttrExtendOperation, "CreateOrUpdateGuildProgress"),
		attribute.String(observability.AttrGuildID, guildID),
		attribute.Int(observability.AttrGuildObjectiveCount, len(req.GetGuildProgress().GetObjectives())),
	)

	// Create or update guild progress in CloudSave
	// This assumes we're storing guild progress as a JSON object
	namespace := req.Namespace
	guildProgressKey := fmt.Sprintf("guildProgress_%s", guildID)
	guildProgressValue := req.GuildProgress
	guildProgress, err := g.storage.SaveGuildProgress(ctx, namespace, guildProgressKey, guildProgressValue)
	if err != nil {
		observability.RecordError(ctx, err, "failed to save guild progress",
			slog.String(observability.AttrGuildID, guildID))
		return nil, status.Errorf(codes.Internal, "Error updating guild progress: %v", err)
	}

	// Return the updated guild progress
	return &pb.CreateOrUpdateGuildProgressResponse{GuildProgress: guildProgress}, nil
}

func (g MyServiceServerImpl) GetGuildProgress(
	ctx context.Context, req *pb.GetGuildProgressRequest,
) (*pb.GetGuildProgressResponse, error) {
	// Annotate the otelgrpc SERVER span with what instrumentation cannot know.
	observability.SpanFromContext(ctx).SetAttributes(
		attribute.String(observability.AttrAGSNamespace, req.GetNamespace()),
	)

	// Rule 4: [package.]Type.Method, proto method name, identical across languages.
	ctx, span := observability.StartSpan(ctx, "GuildService.GetGuildProgress")
	defer span.End()

	guildID := req.GetGuildId()
	span.SetAttributes(
		attribute.String(observability.AttrExtendOperation, "GetGuildProgress"),
		attribute.String(observability.AttrGuildID, guildID),
	)

	// Get guild progress in CloudSave
	namespace := req.Namespace
	guildProgressKey := fmt.Sprintf("guildProgress_%s", guildID)

	guildProgress, err := g.storage.GetGuildProgress(ctx, namespace, guildProgressKey)
	if err != nil {
		observability.RecordError(ctx, err, "failed to get guild progress",
			slog.String(observability.AttrGuildID, guildID))
		return nil, status.Errorf(codes.Internal, "Error getting guild progress: %v", err)
	}

	return &pb.GetGuildProgressResponse{
		GuildProgress: guildProgress,
	}, nil
}
