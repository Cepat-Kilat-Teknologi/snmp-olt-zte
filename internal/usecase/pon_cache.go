package usecase

import (
	"context"
	"errors"
	"fmt"

	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
)

func revisionKey(board, pon int) string { return fmt.Sprintf("board_%d_pon_%d_revision", board, pon) }

func beginPonRead(ctx context.Context, repo repository.OnuRedisRepositoryInterface, namespace func(string) string, board, pon int) (context.Context, string) {
	if cache, ok := repo.(repository.PonCache); ok {
		return cache.BeginPonRead(ctx, namespace(revisionKey(board, pon)))
	}
	return ctx, ""
}

func clearPonCache(ctx context.Context, repo repository.OnuRedisRepositoryInterface, namespace func(string) string, board, pon, onu int) error {
	keys := []string{
		namespace(GenerateRedisKey(RedisKeyTypeONUInfo, board, pon)),
		namespace(fmt.Sprintf("board_%d_pon_%d_serial_list", board, pon)),
		namespace(GenerateRedisKey(RedisKeyTypeEmptyOnuID, board, pon)),
	}
	if onu > 0 {
		keys = append(keys, namespace(GenerateONUDetailRedisKey(board, pon, onu)))
	}
	var err error
	if cache, ok := repo.(repository.PonCache); ok {
		err = cache.ClearPon(ctx, namespace(revisionKey(board, pon)), keys)
	} else {
		for _, key := range keys {
			err = errors.Join(err, repo.Delete(ctx, key))
		}
	}
	if err != nil {
		return apperrors.NewRedisError("delete cache", err)
	}
	return nil
}
