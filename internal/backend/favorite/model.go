package favorite

import (
	"fmt"
	"slices"

	"go-backend/internal/backend/product"
	"go-backend/internal/backend/user"
	"go-backend/pkg/date"
	"go-backend/pkg/id"
	"go-backend/pkg/myerr"
)

//go:generate python $GOENUM

func ErrUserNotMember(listID id.ID[List], userID id.ID[user.User]) error {
	return fmt.Errorf(
		"%w: user %s is not a member of list %s",
		myerr.ErrForbidden,
		userID,
		listID,
	)
}

func ErrProductNotFound(listID id.ID[List], productID id.ID[product.Product]) error {
	return fmt.Errorf(
		"%w: product %s in favorites list %s",
		myerr.ErrNotFound,
		productID,
		listID,
	)
}

type Favorite struct {
	Product   product.Product           `json:"product"`
	CreatedAt date.CreateDate[Favorite] `json:"created_at" swaggertype:"string"`
	UpdatedAt date.UpdateDate[Favorite] `json:"updated_at" swaggertype:"string"`
}

// ENUM(owner=1,admin,editor,viewer)
type MemberType int32

// ENUM(personal=1,group)
type ListType int32

type Member struct {
	UserID    id.ID[user.User]        `json:"user_id" swaggertype:"string"`
	Type      MemberType              `json:"type" swaggertype:"string"`
	CreatedAt date.CreateDate[Member] `json:"created_at" swaggertype:"string"`
	UpdatedAt date.UpdateDate[Member] `json:"updated_at" swaggertype:"string"`
}

type List struct {
	ID        id.ID[List]           `json:"id" swaggertype:"string"`
	Members   []Member              `json:"members" validate:"unique=UserID"`
	CreatedAt date.CreateDate[List] `json:"created_at" swaggertype:"string"`
	UpdatedAt date.UpdateDate[List] `json:"updated_at" swaggertype:"string"`
	Products  []Favorite            `json:"products" validate:"unique=Product.ID"`
	Type      ListType              `json:"type" swaggertype:"string"`
}

func (l List) AllowedToEdit(userID id.ID[user.User]) error {
	for _, member := range l.Members {
		if member.UserID == userID && member.Type <= MemberTypeEditor {
			return nil
		} else if member.UserID == userID {
			return fmt.Errorf("%w: member role is not enough", myerr.ErrForbidden)
		}
	}

	return ErrUserNotMember(l.ID, userID)
}

func (l List) AllowedToView(userID id.ID[user.User]) error {
	exists := slices.ContainsFunc(l.Members, func(e Member) bool {
		return e.UserID == userID
	})

	if exists {
		return ErrUserNotMember(l.ID, userID)
	}

	return nil
}
