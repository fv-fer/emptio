package service

import (
	"context"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// publishSale announces a buyer's confirmation. Publish-after-commit, failures
// logged: a lost event costs the seller a badge until the next confirmation, never a
// wrong number — the count is a projection of DISTINCT buyers, and the listings row
// remains the authority.
func (s *Service) publishSale(ctx context.Context, l *model.Listing) {
	if l.SoldToUserID == nil || l.SaleConfirmedAt == nil {
		return
	}
	evt := model.SaleConfirmedEvent{
		ListingID:   l.ID,
		SellerID:    l.SellerID,
		BuyerID:     *l.SoldToUserID,
		ConfirmedAt: *l.SaleConfirmedAt,
	}
	if err := s.pub.PublishSaleConfirmed(ctx, evt); err != nil {
		s.logger.Error("publish sales.confirmed", "listing_id", l.ID, "error", err)
	}
}

// Sale marks a listing sold on behalf of its seller, optionally naming the buyer they
// picked from the people who messaged them. Naming is a claim, not proof: only that
// buyer's own confirmation counts (see ConfirmSale).
//
// `buyerID == ""` means "sold to somebody else", a first-class answer: plenty of
// sales happen over the phone or in person.
func (s *Service) Sale(ctx context.Context, sellerID, listingID, buyerID string) (*model.Listing, error) {
	l, err := s.owned(ctx, sellerID, listingID)
	if err != nil {
		return nil, err
	}
	l.Derive(time.Now())
	if l.Status == model.StatusSuspended {
		return nil, sharederrors.ErrConflictMsg("oglas je na pregledu")
	}
	if !onOffer(l.State) && l.State != model.StatusPaused {
		return nil, stateConflict(l.State, "prodati se može samo aktivan oglas")
	}
	buyerID = strings.TrimSpace(buyerID)
	if buyerID == sellerID {
		return nil, sharederrors.ErrInvalidInput("buyer_id cannot be the seller")
	}
	applied, err := s.repo.SetSold(ctx, listingID, buyerID)
	if err != nil {
		return nil, err
	}
	if !applied {
		return nil, sharederrors.ErrConflict
	}
	// The hold, if there was one, ends here: the listing has just been sold, and
	// the buyer who was holding it is the first person who needs to know.
	s.endHold(ctx, listingID, model.ReasonSold)
	return s.reload(ctx, "status_changed", listingID)
}

// ConfirmSale is the buyer's side: the person the seller named confirms in the chat
// that the transaction really happened. It is the only thing that earns a verified
// sale, and it can only ever be done by the named buyer, once.
//
// A caller who is not the buyer gets 403 rather than 404: the listing is public, so
// hiding it would be theatre, and "you are not the buyer of this ad" is a sentence the
// interface can show.
func (s *Service) ConfirmSale(ctx context.Context, buyerID, listingID string) (*model.Listing, error) {
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.Status != model.StatusSold {
		return nil, stateConflict(l.State, "potvrditi se može samo prodan oglas")
	}
	if l.SoldToUserID == nil || *l.SoldToUserID != buyerID {
		return nil, sharederrors.ErrForbidden("niste kupac ovog oglasa")
	}
	applied, err := s.repo.ConfirmSale(ctx, listingID, buyerID)
	if err != nil {
		return nil, err
	}
	confirmed, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if confirmed == nil {
		return nil, sharederrors.ErrNotFound
	}
	confirmed.Derive(time.Now())
	if applied {
		// Publish-after-commit, once: a repeated confirmation is a no-op above,
		// so auth-service cannot be told twice about the same pair.
		s.publishSale(ctx, confirmed)
		s.logger.Info("sale confirmed", "listing_id", listingID, "seller_id", confirmed.SellerID, "buyer_id", buyerID)
	}
	return confirmed, nil
}

// MySales lists the caller's confirmed sales newer than `since` — the read behind the
// confetti: the seller sits on their account page, the buyer confirms in the chat, and
// the next poll brings the news.
func (s *Service) MySales(ctx context.Context, sellerID string, since time.Time) ([]model.ConfirmedSale, error) {
	sales, err := s.repo.ConfirmedSalesSince(ctx, sellerID, since)
	if err != nil {
		return nil, err
	}
	if sales == nil {
		sales = []model.ConfirmedSale{}
	}
	return sales, nil
}
