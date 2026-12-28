package checkin

import "math"

// CityCounts is the latest-status tally of the users with check-ins in one city.
type CityCounts struct {
	City                string
	WearingUnderwear    int
	NotWearingUnderwear int
}

// CityStats is a city's latest-status statistics with percentages.
type CityStats struct {
	City                       string
	WearingUnderwearPercent    int
	NotWearingUnderwearPercent int
	UsersWithCheckins          int
}

// Stats is the country-wide latest-status statistics with a per-city breakdown.
type Stats struct {
	WearingUnderwearPercent    int
	NotWearingUnderwearPercent int
	UsersWithCheckins          int
	Cities                     []CityStats
}

// buildStats converts per-city tallies into percentages. Percentages of the
// country are derived from the city tallies, which partition all counted users.
func buildStats(cities []CityCounts) Stats {
	result := Stats{Cities: make([]CityStats, 0, len(cities))}

	var totalUsers, totalNotWearing int
	for _, city := range cities {
		total := city.WearingUnderwear + city.NotWearingUnderwear
		wearingPercent, notWearingPercent := percentPair(city.NotWearingUnderwear, total)

		result.Cities = append(result.Cities, CityStats{
			City:                       city.City,
			WearingUnderwearPercent:    wearingPercent,
			NotWearingUnderwearPercent: notWearingPercent,
			UsersWithCheckins:          total,
		})

		totalUsers += total
		totalNotWearing += city.NotWearingUnderwear
	}

	result.WearingUnderwearPercent, result.NotWearingUnderwearPercent = percentPair(totalNotWearing, totalUsers)
	result.UsersWithCheckins = totalUsers

	return result
}

// percentPair returns the wearing and not-wearing percentages of total users.
// Both are zero when total is zero.
func percentPair(notWearing, total int) (wearingPercent, notWearingPercent int) {
	if total == 0 {
		return 0, 0
	}

	notWearingPercent = percentOf(notWearing, total)

	return 100 - notWearingPercent, notWearingPercent
}

// percentOf returns part rounded to whole percent of total (half away from
// zero), or zero when total is not positive.
func percentOf(part, total int) int {
	if total <= 0 {
		return 0
	}

	return int(math.Round(float64(part*100) / float64(total)))
}
