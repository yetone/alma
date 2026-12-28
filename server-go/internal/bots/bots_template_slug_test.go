package bots

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
)

func TestCreateBotFromTemplateSuffixesTakenSlug(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	if _, err := reg.EnsureDefaultBot(ctx, ""); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}

	first, err := reg.CreateBotFromTemplate(ctx, "planner", CreateBotInput{})
	if err != nil {
		t.Fatalf("first CreateBotFromTemplate: %v", err)
	}
	if first.Slug != "planner" {
		t.Fatalf("first slug = %q, want planner", first.Slug)
	}

	second, err := reg.CreateBotFromTemplate(ctx, "planner", CreateBotInput{})
	if err != nil {
		t.Fatalf("second CreateBotFromTemplate: %v", err)
	}
	if second.Slug != "planner-2" {
		t.Fatalf("second slug = %q, want planner-2", second.Slug)
	}
	if second.Name != first.Name {
		t.Fatalf("second name = %q, want %q (same as a custom bot with a taken name)", second.Name, first.Name)
	}

	third, err := reg.CreateBotFromTemplate(ctx, "planner", CreateBotInput{})
	if err != nil {
		t.Fatalf("third CreateBotFromTemplate: %v", err)
	}
	if third.Slug != "planner-3" {
		t.Fatalf("third slug = %q, want planner-3", third.Slug)
	}

	// An explicit slug from the API still conflicts with 409.
	_, err = reg.CreateBot(ctx, CreateBotInput{Name: "Another Planner", Slug: "planner"})
	var be *Error
	if !errors.As(err, &be) || be.Status != 409 || !strings.Contains(be.Msg, "@planner") {
		t.Fatalf("explicit duplicate slug error = %v, want 409 mentioning @planner", err)
	}

	// An explicit slug override on a template also conflicts with 409.
	_, err = reg.CreateBotFromTemplate(ctx, "planner", CreateBotInput{Slug: "planner"})
	if !errors.As(err, &be) || be.Status != 409 || !strings.Contains(be.Msg, "@planner") {
		t.Fatalf("template explicit duplicate slug error = %v, want 409 mentioning @planner", err)
	}

	// Updating a bot's slug to a taken one still conflicts with 409.
	next := "planner"
	_, err = reg.UpdateBot(ctx, second.ID, UpdateBotInput{Slug: &next})
	if !errors.As(err, &be) || be.Status != 409 || !strings.Contains(be.Msg, "@planner") {
		t.Fatalf("UpdateBot duplicate slug error = %v, want 409 mentioning @planner", err)
	}
	next = "planner-2"
	_, err = reg.UpdateBot(ctx, third.ID, UpdateBotInput{Slug: &next})
	if !errors.As(err, &be) || be.Status != 409 || !strings.Contains(be.Msg, "@planner-2") {
		t.Fatalf("UpdateBot duplicate slug error = %v, want 409 mentioning @planner-2", err)
	}
	next = "planner-lead"
	updated, err := reg.UpdateBot(ctx, third.ID, UpdateBotInput{Slug: &next})
	if err != nil {
		t.Fatalf("UpdateBot free slug: %v", err)
	}
	if updated.Slug != "planner-lead" {
		t.Fatalf("updated slug = %q, want planner-lead", updated.Slug)
	}
}

func TestCreateBotFromTemplateConcurrentSlugs(t *testing.T) {
	ctx := context.Background()
	db, dir := openTestDB(t)
	reg := NewRegistry(func() *sql.DB { return db }, dir)
	if _, err := reg.EnsureDefaultBot(ctx, ""); err != nil {
		t.Fatalf("EnsureDefaultBot: %v", err)
	}

	const n = 6
	var wg sync.WaitGroup
	slugs := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			bot, err := reg.CreateBotFromTemplate(ctx, "planner", CreateBotInput{})
			if err != nil {
				errs[i] = err
				return
			}
			slugs[i] = bot.Slug
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	sort.Strings(slugs)
	want := make([]string, n)
	want[0] = "planner"
	for i := 1; i < n; i++ {
		want[i] = fmt.Sprintf("planner-%d", i+1)
	}
	sort.Strings(want)
	for i := range n {
		if slugs[i] != want[i] {
			t.Fatalf("slugs = %v, want %v", slugs, want)
		}
	}
}
