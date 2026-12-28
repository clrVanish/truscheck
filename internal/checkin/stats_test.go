package checkin

import (
	"slices"
	"testing"
)

func TestBuildStats(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		cities []CityCounts
		want   Stats
	}{
		{
			name:   "nil input",
			cities: nil,
			want:   Stats{Cities: []CityStats{}},
		},
		{
			name:   "empty input",
			cities: []CityCounts{},
			want:   Stats{Cities: []CityStats{}},
		},
		{
			name:   "single wearing user",
			cities: []CityCounts{{City: "Москва", WearingUnderwear: 1}},
			want: Stats{
				WearingUnderwearPercent:    100,
				NotWearingUnderwearPercent: 0,
				UsersWithCheckins:          1,
				Cities: []CityStats{{
					City:                       "Москва",
					WearingUnderwearPercent:    100,
					NotWearingUnderwearPercent: 0,
					UsersWithCheckins:          1,
				}},
			},
		},
		{
			name:   "single not wearing user",
			cities: []CityCounts{{City: "Москва", NotWearingUnderwear: 1}},
			want: Stats{
				WearingUnderwearPercent:    0,
				NotWearingUnderwearPercent: 100,
				UsersWithCheckins:          1,
				Cities: []CityStats{{
					City:                       "Москва",
					WearingUnderwearPercent:    0,
					NotWearingUnderwearPercent: 100,
					UsersWithCheckins:          1,
				}},
			},
		},
		{
			name:   "one not wearing of three rounds to 33",
			cities: []CityCounts{{City: "Москва", WearingUnderwear: 2, NotWearingUnderwear: 1}},
			want: Stats{
				WearingUnderwearPercent:    67,
				NotWearingUnderwearPercent: 33,
				UsersWithCheckins:          3,
				Cities: []CityStats{{
					City:                       "Москва",
					WearingUnderwearPercent:    67,
					NotWearingUnderwearPercent: 33,
					UsersWithCheckins:          3,
				}},
			},
		},
		{
			name:   "one not wearing of eight rounds half away from zero",
			cities: []CityCounts{{City: "Москва", WearingUnderwear: 7, NotWearingUnderwear: 1}},
			want: Stats{
				WearingUnderwearPercent:    87,
				NotWearingUnderwearPercent: 13,
				UsersWithCheckins:          8,
				Cities: []CityStats{{
					City:                       "Москва",
					WearingUnderwearPercent:    87,
					NotWearingUnderwearPercent: 13,
					UsersWithCheckins:          8,
				}},
			},
		},
		{
			name:   "equal split",
			cities: []CityCounts{{City: "Москва", WearingUnderwear: 2, NotWearingUnderwear: 2}},
			want: Stats{
				WearingUnderwearPercent:    50,
				NotWearingUnderwearPercent: 50,
				UsersWithCheckins:          4,
				Cities: []CityStats{{
					City:                       "Москва",
					WearingUnderwearPercent:    50,
					NotWearingUnderwearPercent: 50,
					UsersWithCheckins:          4,
				}},
			},
		},
		{
			name: "two cities keep order and sum country totals",
			cities: []CityCounts{
				{City: "Москва", WearingUnderwear: 2, NotWearingUnderwear: 1},
				{City: "Омск", WearingUnderwear: 7, NotWearingUnderwear: 1},
			},
			want: Stats{
				WearingUnderwearPercent:    82,
				NotWearingUnderwearPercent: 18,
				UsersWithCheckins:          11,
				Cities: []CityStats{
					{
						City:                       "Москва",
						WearingUnderwearPercent:    67,
						NotWearingUnderwearPercent: 33,
						UsersWithCheckins:          3,
					},
					{
						City:                       "Омск",
						WearingUnderwearPercent:    87,
						NotWearingUnderwearPercent: 13,
						UsersWithCheckins:          8,
					},
				},
			},
		},
		{
			name: "reversed city input keeps its order",
			cities: []CityCounts{
				{City: "Омск", WearingUnderwear: 7, NotWearingUnderwear: 1},
				{City: "Москва", WearingUnderwear: 2, NotWearingUnderwear: 1},
			},
			want: Stats{
				WearingUnderwearPercent:    82,
				NotWearingUnderwearPercent: 18,
				UsersWithCheckins:          11,
				Cities: []CityStats{
					{
						City:                       "Омск",
						WearingUnderwearPercent:    87,
						NotWearingUnderwearPercent: 13,
						UsersWithCheckins:          8,
					},
					{
						City:                       "Москва",
						WearingUnderwearPercent:    67,
						NotWearingUnderwearPercent: 33,
						UsersWithCheckins:          3,
					},
				},
			},
		},
		{
			name:   "zero count city has zero percentages",
			cities: []CityCounts{{City: "Пусто"}},
			want: Stats{
				WearingUnderwearPercent:    0,
				NotWearingUnderwearPercent: 0,
				UsersWithCheckins:          0,
				Cities: []CityStats{{
					City:                       "Пусто",
					WearingUnderwearPercent:    0,
					NotWearingUnderwearPercent: 0,
					UsersWithCheckins:          0,
				}},
			},
		},
		{
			name: "zero count city among populated cities",
			cities: []CityCounts{
				{City: "Москва", WearingUnderwear: 1},
				{City: "Пусто"},
			},
			want: Stats{
				WearingUnderwearPercent:    100,
				NotWearingUnderwearPercent: 0,
				UsersWithCheckins:          1,
				Cities: []CityStats{
					{
						City:                       "Москва",
						WearingUnderwearPercent:    100,
						NotWearingUnderwearPercent: 0,
						UsersWithCheckins:          1,
					},
					{
						City:                       "Пусто",
						WearingUnderwearPercent:    0,
						NotWearingUnderwearPercent: 0,
						UsersWithCheckins:          0,
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := buildStats(tc.cities)

			if got.Cities == nil {
				t.Fatal("Cities = nil, want non-nil slice")
			}
			if got.WearingUnderwearPercent != tc.want.WearingUnderwearPercent {
				t.Errorf("WearingUnderwearPercent = %d, want %d", got.WearingUnderwearPercent, tc.want.WearingUnderwearPercent)
			}
			if got.NotWearingUnderwearPercent != tc.want.NotWearingUnderwearPercent {
				t.Errorf("NotWearingUnderwearPercent = %d, want %d", got.NotWearingUnderwearPercent, tc.want.NotWearingUnderwearPercent)
			}
			if got.UsersWithCheckins != tc.want.UsersWithCheckins {
				t.Errorf("UsersWithCheckins = %d, want %d", got.UsersWithCheckins, tc.want.UsersWithCheckins)
			}
			if !slices.Equal(got.Cities, tc.want.Cities) {
				t.Errorf("Cities = %+v, want %+v", got.Cities, tc.want.Cities)
			}

			if got.UsersWithCheckins > 0 && got.WearingUnderwearPercent+got.NotWearingUnderwearPercent != 100 {
				t.Errorf("country percentages sum = %d, want 100",
					got.WearingUnderwearPercent+got.NotWearingUnderwearPercent)
			}

			cityUsers := 0
			for _, city := range got.Cities {
				cityUsers += city.UsersWithCheckins
				if city.UsersWithCheckins > 0 && city.WearingUnderwearPercent+city.NotWearingUnderwearPercent != 100 {
					t.Errorf("city %q percentages sum = %d, want 100",
						city.City, city.WearingUnderwearPercent+city.NotWearingUnderwearPercent)
				}
			}
			if cityUsers != got.UsersWithCheckins {
				t.Errorf("sum of city users = %d, want %d", cityUsers, got.UsersWithCheckins)
			}
		})
	}
}
