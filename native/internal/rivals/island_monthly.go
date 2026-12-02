package rivals

import (
	"fmt"
	"os"
)

const firstIslandRotation = 11 // December 2026, the first season with Storm Island events.

type islandTheme struct {
	title, kind, phrase string
	tracks              [5]int64
	restriction         string
	value, class        int64
	tod, weather        int64
	moisture            float64
}

// The Storm Island campaign in Anthem 1.0.0.64 uses dry CloudyFog (9) and
// StormTropicalCloudyA (11) with full wetness and precipitation. The two
// car restrictions each have rentals in the server's official catalog.
var islandThemes = [...]islandTheme{
	{
		title: "Rally in the Fog", kind: "body", phrase: "Production Rally cars only, B class",
		tracks: [5]int64{1033, 1027, 1028, 1034, 1035}, restriction: "BodyFamilyId", value: 34, class: 2,
		tod: 900, weather: 9,
	},
	{
		title: "Tropical Storm Raid", kind: "model", phrase: "Bowler EXR S only, A class",
		tracks: [5]int64{1050, 1051, 1052, 1053, 1054}, restriction: "ModelId", value: 1494, class: 3,
		tod: 1500, weather: 11, moisture: 1,
	},
}

// generateRotation leaves stored slates alone. New slates from December 2026
// reserve two of the twelve slots for the island.
func (c *Catalog) generateRotation(month, n int64) ([]*Event, error) {
	if month < firstIslandRotation {
		return c.Generate(month, n)
	}
	events, err := c.generateMainland(month, n, EventsPerRotation-len(islandThemes), true)
	if err != nil {
		return nil, err
	}
	if os.Getenv("FH2MP_MAINLAND_ISLAND_WEATHER") == "1" {
		for i, label := range [...]string{"Fog", "Tropical Storm"} {
			if i >= len(events) {
				break
			}
			e := events[len(events)-1-i]
			theme := islandThemes[i]
			e.Name = trunc(label+": "+e.Name, 120)
			e.Weather = ip(theme.weather)
			e.Wetness, e.Precip = &theme.moisture, &theme.moisture
			e.Description, err = c.Describe(e, e.TrackName)
			if err != nil {
				return nil, err
			}
		}
	}
	names, err := c.Names()
	if err != nil {
		return nil, err
	}
	for _, theme := range islandThemes {
		track := theme.tracks[(month-firstIslandRotation+n)%int64(len(theme.tracks))]
		length, _, ok, err := c.Cars.RouteInfo(track)
		if err != nil {
			return nil, err
		}
		if !ok || names.Track[track][0] == "" {
			return nil, fmt.Errorf("island Monthly Rivals track %d is missing from the catalog", track)
		}
		name, short := names.Track[track][0], names.Track[track][1]
		if short == "" {
			short = name
		}
		e := &Event{
			ID: rotationEventID(month, n, len(events)), Track: track, Laps: 1, Length: length,
			Kind: theme.kind, Attrs: Attrs{{K: theme.restriction, V: theme.value}, {K: "CarClassId", V: theme.class}}, Cls: ip(theme.class),
			Name: trunc(theme.title+": "+short, 120), TrackName: trunc(name, 60), Phrase: theme.phrase,
			Tod: ip(theme.tod), Weather: ip(theme.weather), Wetness: &theme.moisture, Precip: &theme.moisture,
		}
		e.Description, err = c.Describe(e, name)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}
