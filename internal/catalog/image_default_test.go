package catalog

import (
	"context"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/imageprovider"
)

func TestSeedreamCatalogUsesNativeArkDefaultWithoutInventingModelSize(t *testing.T) {
	c := fixture(t)
	view, err := c.Save(context.Background(), Document{Providers: []Provider{{ID: "native-image", Name: "Image", Kind: imageprovider.Kind, Enabled: true, Models: []Model{{ID: "native-image-model", Slug: imageprovider.SeedreamModel, Enabled: true, Capabilities: []string{"image_generation"}}}}}}, 0, "", nil)
	if err != nil || len(view.Providers) != 1 || view.Providers[0].BaseURL != imageprovider.DefaultBaseURL {
		t.Fatal("image provider lacks native default", err)
	}
	// The endpoint default does not change Source's model-specific size rules.
	if _, err = imageprovider.Prepare(imageprovider.SeedreamModel, []byte(`{"prompt":"synthetic"}`)); err == nil {
		t.Fatal("invented supported default size")
	}
}
