package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/samber/do/v2"

	"go-backend/internal/backend/auth/api"
	"go-backend/internal/backend/favorite"
	"go-backend/internal/backend/favorite/service"
	"go-backend/internal/backend/product"
	"go-backend/pkg/api/rest/rerr"
	"go-backend/pkg/id"
)

type ProductList struct {
	ProductIDs []string `json:"product_ids"`
}

type Handler struct {
	rerr.BaseHandler

	service *service.Service
	log     zerolog.Logger
}

// Register provides the /favorite handler on the Protected group. Building it mounts its routes.
func Register(i do.Injector) {
	do.Provide(i, func(i do.Injector) (*Handler, error) {
		return RegisterREST(
			do.MustInvoke[api.Protected](i).RouterGroup,
			do.MustInvoke[*service.Service](i),
			do.MustInvoke[zerolog.Logger](i),
		), nil
	})
}

func RegisterREST(r *gin.RouterGroup, service *service.Service, log zerolog.Logger) *Handler {
	group := r.Group("/favorite")

	log = log.With().Str("component", "favorites rest handler").Logger()
	h := Handler{
		BaseHandler: rerr.NewBaseHandler(log),
		service:     service,
		log:         log,
	}

	group.GET("/id/:id", h.GetFavoriteListByID)
	group.GET("/user", h.GetUserLists)
	group.DELETE("/id/:id/product", h.DeleteProductList)
	group.POST("/id/:id/product", h.AppendProductList)

	return &h
}

// @Summary	get list of favorite products by id
// @ID			get-favorite-list-id
// @Tags		Favorites
//
// @Param		id	path	string	true	"id of favorites list"
// @Produce	json
// @Success	200 {object} favorite.List
// @Router		/favorite/id/{id} [get]
// @Security	ApiKeyAuth
func (h *Handler) GetFavoriteListByID(c *gin.Context) {
	listID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.String(http.StatusBadRequest, "id must be valid uuid")
		return
	}

	models, err := h.service.GetListByID(
		c,
		id.ID[favorite.List]{UUID: listID},
		api.GetUserID(c),
	)
	if err != nil {
		h.HandleError(c, err)
		return
	}

	c.JSON(http.StatusOK, models)
}

// @Summary	add new products to list of favorties
// @ID			add-favorite-products
// @Tags		Favorites
//
// @Param		id			path	string				true	"id of favorites list"
// @Param		products	body	ProductList	true	"ids of new products"
// @Produce	json
// @Success	200 {object} favorite.List
// @Accept		json
// @Router		/favorite/id/{id}/product [post]
// @Security	ApiKeyAuth
func (h *Handler) AppendProductList(ctx *gin.Context) {
	var req ProductList

	if err := ctx.BindJSON(&req); err != nil {
		ctx.String(http.StatusBadRequest, "can't decode request")
		return
	}

	rawListID := ctx.Param("id")

	listUUID, err := uuid.Parse(rawListID)
	if err != nil {
		ctx.String(http.StatusBadRequest, "list id must be valid UUID")
		return
	}

	idList := make([]id.ID[product.Product], 0, len(req.ProductIDs))
	for _, rawID := range req.ProductIDs {
		parsedUUID, parseError := uuid.Parse(rawID)
		if parseError != nil {
			ctx.String(http.StatusBadRequest, "id must be valid UUID")
			return
		}

		idList = append(idList, id.ID[product.Product]{UUID: parsedUUID})
	}

	model, err := h.service.AddProducts(
		ctx,
		id.ID[favorite.List]{UUID: listUUID},
		api.GetUserID(ctx),
		idList,
	)
	if err != nil {
		h.log.Err(err).Msg("adding products")
		ctx.String(http.StatusInternalServerError, "internal error")
		return
	}

	ctx.JSON(http.StatusOK, model)
}

// @Summary	remove some products from favorite list
// @ID			remove-favorite-products
// @Tags		Favorites
//
// @Param		id			path	string				true	"id of favorites list"
// @Param		products	body	ProductList	true	"ids of new products"
// @Produce	json
// @Success	200 {object} favorite.List
// @Accept		json
// @Router		/favorite/id/{id}/product [delete]
// @Security	ApiKeyAuth
func (h *Handler) DeleteProductList(ctx *gin.Context) {
	var req ProductList

	if err := ctx.BindJSON(&req); err != nil {
		ctx.String(http.StatusBadRequest, "can't decode request")
		return
	}

	rawListID := ctx.Param("id")
	listUUID, err := uuid.Parse(rawListID)
	if err != nil {
		ctx.String(http.StatusBadRequest, "list id must be valid UUID")
		return
	}

	idList := make([]id.ID[product.Product], 0, len(req.ProductIDs))
	for _, rawID := range req.ProductIDs {
		parsedUUID, parseError := uuid.Parse(rawID)
		if parseError != nil {
			ctx.String(http.StatusBadRequest, "id must be valid UUID")
			return
		}

		idList = append(idList, id.ID[product.Product]{UUID: parsedUUID})
	}

	model, err := h.service.DeleteProducts(
		ctx,
		id.ID[favorite.List]{UUID: listUUID},
		api.GetUserID(ctx),
		idList,
	)
	if err != nil {
		h.HandleError(ctx, err)
		return
	}

	ctx.JSON(http.StatusOK, model)
}

// @Summary	get all favorites lists, related to logged user
// @ID			get-user-favorites-lists
// @Tags		Favorites
//
// @Produce	json
// @Success	200 {array} favorite.List
// @Router		/favorite/user [get]
// @Security	ApiKeyAuth
func (h *Handler) GetUserLists(c *gin.Context) {
	models, err := h.service.GetListsByUserID(c.Copy(), api.GetUserID(c))
	if err != nil {
		h.log.Err(err).Stringer("user_id", api.GetUserID(c)).Msg("getting user favorites lists")
		h.HandleError(c, err)
		return
	}

	c.JSON(http.StatusOK, models)
}
