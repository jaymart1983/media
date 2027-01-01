package domain

import (
	"context"
	"testing"
)

func TestNonLibraryFlowBlocksForeignAndObscureItems(t *testing.T) {
	flow := DefaultNonLibraryFlow()
	policy := CompileNonLibraryPolicy(flow)

	if !policy.Enabled || !policy.FeedDiscover || !policy.FeedForYou {
		t.Fatalf("expected default Non-Library flow enabled for discover & for_you: %+v", policy)
	}
	if !policy.IncludeCinema || !policy.IncludeTrending || !policy.IncludePopular || !policy.IncludeBlockbusters {
		t.Fatalf("expected cinema/trending/popular/blockbusters enabled by default")
	}
	if len(policy.ProviderIDs) < 8 {
		t.Fatalf("expected >=8 default streaming provider IDs, got %v", policy.ProviderIDs)
	}

	// 1. Japanese pro-wrestling event: "Stardom New Year Stars 2021 ~ Day 5"
	stardom := DiscoverItem{
		TMDBID:           999001,
		MediaType:        "movie",
		Title:            "Stardom New Year Stars 2021 ~ Day 5",
		Year:             2021,
		ReleaseDate:      "2021-01-10",
		OriginalLanguage: "ja",
		OriginCountry:    []string{"JP"},
		VoteCount:        1,
		Popularity:       1.2,
	}
	if ok, reason := policy.MatchesItem(stardom, false); ok {
		t.Fatalf("expected Stardom Japanese item to be rejected by default flow, but it passed")
	} else if reason == "" {
		t.Fatalf("expected non-empty rejection reason")
	}

	// 2. Korean Netflix show with English dub/subtitles (OriginalLanguage = "ko")
	koreanDub := DiscoverItem{
		TMDBID:           999002,
		MediaType:        "tv",
		Title:            "Foreign Dubbed Show",
		Year:             2025,
		ReleaseDate:      "2025-05-01",
		OriginalLanguage: "ko",
		OriginCountry:    []string{"KR"},
		VoteCount:        800,
		VoteAverage:      8.1,
	}
	if ok, _ := policy.MatchesItem(koreanDub, false); ok {
		t.Fatalf("expected non-English original language title to be blocked when no_dubbed_foreign / no_subtitled_only is true")
	}

	// 3. Mainstream US English movie (unowned) -> MUST PASS
	wildRobot := DiscoverItem{
		TMDBID:           1184918,
		MediaType:        "movie",
		Title:            "The Wild Robot",
		Year:             2024,
		ReleaseDate:      "2024-09-27",
		OriginalLanguage: "en",
		OriginCountry:    []string{"US"},
		VoteCount:        3500,
		VoteAverage:      8.4,
	}
	if ok, reason := policy.MatchesItem(wildRobot, false); !ok {
		t.Fatalf("expected mainstream US English movie to pass, got rejected: %s", reason)
	}
	// Owned item -> rejected when ExcludeOwned is enabled
	if ok, _ := policy.MatchesItem(wildRobot, true); ok {
		t.Fatalf("expected owned movie to be excluded from Non-Library table")
	}
}

func TestMediaFlowStoreAndPolicyCache(t *testing.T) {
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	ctx := context.Background()

	flows, err := svc.EnsureDefaultMediaFlows(ctx)
	if err != nil {
		t.Fatalf("EnsureDefaultMediaFlows failed: %v", err)
	}
	if len(flows) != 2 {
		t.Fatalf("expected 2 seeded default flows, got %d", len(flows))
	}

	// Modify language node to allow Spanish + English
	nl := flows[0]
	for i := range nl.Graph.Nodes {
		if nl.Graph.Nodes[i].Kind == "language" {
			nl.Graph.Nodes[i].Config["languages"] = []string{"en", "es"}
		}
	}
	if err := store.UpsertMediaFlow(ctx, &nl); err != nil {
		t.Fatalf("UpsertMediaFlow failed: %v", err)
	}
	svc.invalidateFlowPolicies()

	pol := svc.ActiveNonLibraryPolicy(ctx)
	if len(pol.Languages) != 2 {
		t.Fatalf("expected 2 compiled languages, got %v", pol.Languages)
	}

	dlPol := svc.ActiveDownloadPolicy(ctx)
	if !dlPol.RejectCAMTS || len(dlPol.BlockedTerms) == 0 {
		t.Fatalf("expected CAM/TS rejection enabled in default download pipeline")
	}
}
