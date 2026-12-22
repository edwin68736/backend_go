package branch

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestIsRestaurantClient(t *testing.T) {
	cases := map[string]bool{"tukichef": true, " Tukichef ": true, "": false, "tukifac": false}
	for hdr, want := range cases {
		app := fiber.New()
		var got bool
		app.Get("/", func(c fiber.Ctx) error { got = IsRestaurantClient(c); return nil })
		req := httptest.NewRequest("GET", "/", nil)
		if hdr != "" {
			req.Header.Set(HeaderClientApp, hdr)
		}
		if _, err := app.Test(req); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("X-Client-App=%q: got %v want %v", hdr, got, want)
		}
	}
}
