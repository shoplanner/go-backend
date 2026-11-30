package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/samber/do/v2"
	"github.com/samber/lo"

	"go-backend/internal/backend/product"
	"go-backend/internal/backend/shopmap"
	"go-backend/internal/backend/shopmap/repo/sqlgen"
	"go-backend/internal/backend/shopmap/service"
	"go-backend/internal/backend/user"
	"go-backend/pkg/date"
	"go-backend/pkg/god"
	"go-backend/pkg/id"
)

//go:generate python $SQLC_HELPER

type ShopMapRepo struct {
	queries *sqlgen.Queries
	db      *sql.DB
}

func Register(i do.Injector) {
	do.Provide(i, func(i do.Injector) (service.Repo, error) {
		return NewShopMapRepo(
			do.MustInvoke[context.Context](i),
			do.MustInvoke[*sql.DB](i),
		)
	})
}

func NewShopMapRepo(ctx context.Context, db *sql.DB) (*ShopMapRepo, error) {
	queries := sqlgen.New(db)

	if err := queries.InitShopMaps(ctx); err != nil {
		return nil, wrapErr(fmt.Errorf("can't init shop maps table: %w", err))
	} else if err = queries.InitShopMapCategories(ctx); err != nil {
		return nil, wrapErr(fmt.Errorf("can't init shop map categories: %w", err))
	} else if err = queries.InitShopMapViewers(ctx); err != nil {
		return nil, wrapErr(fmt.Errorf("can't init shop map viewers: %w", err))
	}

	return &ShopMapRepo{queries: queries, db: db}, nil
}

// beginTx opens a read-write transaction with the driver defaults; it exists so the
// fully-spelled TxOptions literal lives in exactly one place.
func (s *ShopMapRepo) beginTx(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelDefault, ReadOnly: false})
	if err != nil {
		return nil, fmt.Errorf("can't start transaction: %w", err)
	}

	return tx, nil
}

// Create implements service.repo.
func (s *ShopMapRepo) Create(ctx context.Context, model shopmap.ShopMap) error {
	tx, err := s.beginTx(ctx)
	if err != nil {
		return err
	}

	defer func() { checkRollback(tx.Rollback()) }()

	qtx := s.queries.WithTx(tx)

	err = qtx.CreateShopMap(ctx, sqlgen.CreateShopMapParams{
		ID:        model.ID.String(),
		Title:     model.Title,
		OwnerID:   model.OwnerID.String(),
		CreatedAt: model.CreatedAt.Time,
		UpdatedAt: model.UpdatedAt.Time,
	})
	if err != nil {
		return fmt.Errorf("can't insert shop map: %w", err)
	}

	if err = insertViewers(ctx, qtx, model.ID, model.ViewerIDList); err != nil {
		return fmt.Errorf("can't insert viewers for shop map %s: %w", model.ID, err)
	}

	if err = insertCategories(ctx, qtx, model.ID, model.CategoryList); err != nil {
		return wrapErr(fmt.Errorf("can't insert categories of shop map %s: %w", model.ID, err))
	}

	return wrapErr(tx.Commit())
}

func (s *ShopMapRepo) Delete(ctx context.Context, mapID id.ID[shopmap.ShopMap]) error {
	tx, err := s.beginTx(ctx)
	if err != nil {
		return err
	}
	defer func() { checkRollback(tx.Rollback()) }()

	qtx := s.queries.WithTx(tx)

	if err = qtx.DeleteCategoriesByMapID(ctx, mapID.String()); err != nil {
		return fmt.Errorf("can't delete shop map %s categories: %w", mapID, err)
	}
	if err = qtx.DeleteViewers(ctx, mapID.String()); err != nil {
		return fmt.Errorf("can't delete shop map %s viewers: %w", mapID, err)
	}
	if err = qtx.DeleteShopMap(ctx, mapID.String()); err != nil {
		return fmt.Errorf("can't delete shop map %s: %w", mapID, err)
	}

	return wrapErr(tx.Commit())
}

func (s *ShopMapRepo) GetAndUpdate(
	ctx context.Context,
	mapID id.ID[shopmap.ShopMap],
	updateFunc func(shopmap.ShopMap) (shopmap.ShopMap, error),
) (shopmap.ShopMap, error) {
	tx, err := s.beginTx(ctx)
	if err != nil {
		return shopmap.ShopMap{}, err
	}
	defer func() { checkRollback(tx.Rollback()) }()

	qtx := s.queries.WithTx(tx)

	oldModel, err := s.getByID(ctx, qtx, mapID)
	if err != nil {
		return oldModel, err
	}

	model, err := updateFunc(oldModel)
	if err != nil {
		return model, err
	}

	if err = update(ctx, qtx, model); err != nil {
		return model, err
	}

	return model, wrapErr(tx.Commit())
}

// GetByID implements service.repo.
func (s *ShopMapRepo) GetByID(ctx context.Context, mapID id.ID[shopmap.ShopMap]) (shopmap.ShopMap, error) {
	tx, err := s.beginTx(ctx)
	if err != nil {
		return shopmap.ShopMap{}, err
	}
	defer func() { checkRollback(tx.Rollback()) }()

	qtx := s.queries.WithTx(tx)

	model, err := s.getByID(ctx, qtx, mapID)
	if err != nil {
		return model, err
	}

	return model, wrapErr(tx.Commit())
}

// GetByUserID implements service.repo.
func (s *ShopMapRepo) GetByUserID(ctx context.Context, userID id.ID[user.User]) ([]shopmap.ShopMap, error) {
	tx, err := s.beginTx(ctx)
	if err != nil {
		return nil, err
	}

	defer func() { checkRollback(tx.Rollback()) }()

	qtx := s.queries.WithTx(tx)

	viewerMapIDList, err := qtx.GetMapsWithViewer(ctx, userID.String())
	if err != nil {
		return nil, fmt.Errorf("can't get maps of viewer %s: %w", userID, err)
	}

	shopMapList, err := qtx.GetByListID(ctx, viewerMapIDList)
	if err != nil {
		return nil, fmt.Errorf("can't get shop maps of user %s: %w", userID, err)
	}

	ownerMapList, err := qtx.GetByOwnerID(ctx, userID.String())
	if err != nil {
		return nil, fmt.Errorf("can't get owner maps of user %s: %w", userID, err)
	}

	shopMapList = append(shopMapList, ownerMapList...)

	mapListID := lo.Map(shopMapList, func(item sqlgen.ShopMap, _ int) string { return item.ID })

	categoryListDAO, err := qtx.GetCategoriesByListID(ctx, mapListID)
	if err != nil {
		return nil, fmt.Errorf("can't get shop map categories of user %s: %w", userID, err)
	}

	viewerListDAO, err := qtx.GetViewersByListID(ctx, mapListID)
	if err != nil {
		return nil, fmt.Errorf("can't get viewers of shop maps user %s: %w", userID, err)
	}

	idMapToCategories := make(map[string][]sqlgen.ShopMapCategory, len(mapListID))
	idMapToViewers := make(map[string][]sqlgen.ShopMapViewer, len(mapListID))

	for _, category := range categoryListDAO {
		idMapToCategories[category.MapID] = append(idMapToCategories[category.MapID], category)
	}

	for _, viewer := range viewerListDAO {
		idMapToViewers[viewer.MapID] = append(idMapToViewers[viewer.MapID], viewer)
	}

	models := make([]shopmap.ShopMap, 0, len(mapListID))
	for _, shopMap := range shopMapList {
		models = append(models, entityToModel(shopMap, idMapToCategories[shopMap.ID], idMapToViewers[shopMap.ID]))
	}

	return models, wrapErr(tx.Commit())
}

func (s *ShopMapRepo) getByID(
	ctx context.Context,
	qtx *sqlgen.Queries,
	mapID id.ID[shopmap.ShopMap],
) (shopmap.ShopMap, error) {
	shopMap, err := qtx.GetByID(ctx, mapID.String())
	if err != nil {
		return shopmap.ShopMap{}, fmt.Errorf("can't get shop map %s: %w", mapID, err)
	}

	categories, err := qtx.GetCategoriesByID(ctx, mapID.String())
	if err != nil {
		return shopmap.ShopMap{}, fmt.Errorf("can't get shop map %s categories: %w", mapID, err)
	}

	viewers, err := qtx.GetViewersByMapID(ctx, mapID.String())
	if err != nil {
		return shopmap.ShopMap{}, fmt.Errorf("can't get shop map %s viewers: %w", mapID, err)
	}

	return entityToModel(shopMap, categories, viewers), nil
}

func update(ctx context.Context, qtx *sqlgen.Queries, newModel shopmap.ShopMap) error {
	err := qtx.UpdateShopMap(ctx, sqlgen.UpdateShopMapParams{
		Title:     newModel.Title,
		OwnerID:   newModel.OwnerID.String(),
		UpdatedAt: newModel.UpdatedAt.Time,
		ID:        newModel.ID.String(),
	})
	if err != nil {
		return fmt.Errorf("can't update shop map %s: %w", newModel.ID, err)
	}

	// remove all categories because I can

	if err = qtx.DeleteCategoriesByMapID(ctx, newModel.ID.String()); err != nil {
		return fmt.Errorf("failed to clear old categories: %w", err)
	}
	if err = insertCategories(ctx, qtx, newModel.ID, newModel.CategoryList); err != nil {
		return fmt.Errorf("failed to insert updated categories: %w", err)
	}

	if err = qtx.DeleteViewers(ctx, newModel.ID.String()); err != nil {
		return fmt.Errorf("failed to clear all viewers: %w", err)
	}

	if err = insertViewers(ctx, qtx, newModel.ID, newModel.ViewerIDList); err != nil {
		return fmt.Errorf("failed to insert updated viewers: %w", err)
	}

	return nil
}

// SQLite has no bulk-load statement, so rows go in one INSERT at a time; every caller
// already runs inside a transaction, which keeps this atomic.
func insertViewers(
	ctx context.Context,
	qtx *sqlgen.Queries,
	mapID id.ID[shopmap.ShopMap],
	viewerIDList []id.ID[user.User],
) error {
	for _, userID := range viewerIDList {
		err := qtx.InsertViewer(ctx, sqlgen.InsertViewerParams{
			MapID:  mapID.String(),
			UserID: userID.String(),
		})
		if err != nil {
			return fmt.Errorf("can't insert viewer %s: %w", userID, err)
		}
	}

	return nil
}

func insertCategories(
	ctx context.Context,
	qtx *sqlgen.Queries,
	mapID id.ID[shopmap.ShopMap],
	categoryList []product.Category,
) error {
	for index, category := range categoryList {
		err := qtx.InsertCategory(ctx, sqlgen.InsertCategoryParams{
			MapID:    mapID.String(),
			Number:   int64(index),
			Category: string(category),
		})
		if err != nil {
			return fmt.Errorf("can't insert category %q: %w", category, err)
		}
	}

	return nil
}

func entityToModel(
	shopMap sqlgen.ShopMap,
	categories []sqlgen.ShopMapCategory,
	viewers []sqlgen.ShopMapViewer,
) shopmap.ShopMap {
	model := shopmap.ShopMap{
		Options: shopmap.Options{
			Title:        shopMap.Title,
			CategoryList: make([]product.Category, len(categories)),
			ViewerIDList: lo.Map(viewers, func(item sqlgen.ShopMapViewer, _ int) id.ID[user.User] {
				return id.ID[user.User]{UUID: god.Believe(uuid.Parse(item.UserID))}
			}),
		},
		ID:        id.ID[shopmap.ShopMap]{UUID: god.Believe(uuid.Parse(shopMap.ID))},
		OwnerID:   id.ID[user.User]{UUID: god.Believe(uuid.Parse(shopMap.OwnerID))},
		CreatedAt: date.CreateDate[shopmap.ShopMap]{Time: shopMap.CreatedAt},
		UpdatedAt: date.UpdateDate[shopmap.ShopMap]{Time: shopMap.UpdatedAt},
	}

	for _, categoryDao := range categories {
		model.CategoryList[categoryDao.Number] = product.Category(categoryDao.Category)
	}

	return model
}

func wrapErr(err error) error {
	if err != nil {
		return fmt.Errorf("shopmap sqlite repo: %w", err)
	}

	return nil
}

func checkRollback(err error) {
	if wrapped := wrapErr(err); wrapped != nil && !errors.Is(err, sql.ErrTxDone) {
		log.Err(wrapped).Msg("rollback failed")
	}
}
