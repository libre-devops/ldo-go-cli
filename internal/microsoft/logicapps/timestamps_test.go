package logicapps

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var moment = time.Date(2026, 1, 31, 9, 5, 7, 123456000, time.UTC)

func TestTimestampsAreReadAsUTCWhateverTheySay(t *testing.T) {
	for text, want := range map[string]time.Time{
		"2026-01-31T09:05:07.1234567Z": moment,
		"2026-01-31T10:05:07+01:00":    moment.Truncate(time.Second),
		"2026-01-31T09:05:07":          moment.Truncate(time.Second),
		"  2026-01-31 09:05:07,5  ":    moment.Truncate(time.Second).Add(500 * time.Millisecond),
		"20260131T090507-0030":         moment.Truncate(time.Second).Add(30 * time.Minute),
		"2026-W05-6":                   time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC),
		"2026W05":                      time.Date(2026, 1, 26, 0, 0, 0, 0, time.UTC),
	} {
		got, err := ParseTimestamp(text)
		if err != nil || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("%s: %v %v, want %v", text, got, err, want)
		}
	}
}

func TestWhatIsNotATimestampIsRefused(t *testing.T) {
	for name, test := range map[string]struct {
		value any
		want  string
	}{
		"text":      {"yesterday", "not an ISO 8601 timestamp: 'yesterday'"},
		"number":    {json.Number("20260131"), "a timestamp is text, not 20260131"},
		"null":      {nil, "a timestamp is text, not None"},
		"short":     {"2026", "not an ISO 8601 timestamp: '2026'"},
		"month":     {"2026-13-01", "not an ISO 8601 timestamp: '2026-13-01'"},
		"day":       {"2026-02-30", "not an ISO 8601 timestamp: '2026-02-30'"},
		"hour":      {"2026-01-31T24:00:00", "not an ISO 8601 timestamp: '2026-01-31T24:00:00'"},
		"offset":    {"2026-01-31T09:00:00+24:00", "not an ISO 8601 timestamp: '2026-01-31T09:00:00+24:00'"},
		"week":      {"2026-W54-1", "not an ISO 8601 timestamp: '2026-W54-1'"},
		"trailing":  {"2026-01-31T09:00:00Zx", "not an ISO 8601 timestamp: '2026-01-31T09:00:00Zx'"},
		"too early": {"0001-01-01T00:00:00+01:00", "OverflowError: date value out of range"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseTimestamp(test.value); err == nil || err.Error() != test.want {
				t.Errorf("%v, want %s", err, test.want)
			}
		})
	}
}

func TestDotnetFormatsAreWrittenAsDotnetWritesThem(t *testing.T) {
	for layout, want := range map[string]string{
		"o":                    "2026-01-31T09:05:07.1234560Z",
		"s":                    "2026-01-31T09:05:07",
		"u":                    "2026-01-31 09:05:07Z",
		"R":                    "Sat, 31 Jan 2026 09:05:07 GMT",
		"yyyy-MM-dd":           "2026-01-31",
		"dd/MM/yy HH:mm":       "31/01/26 09:05",
		"d MMMM yyyy, dddd":    "31 January 2026, Saturday",
		"h:mm tt":              "9:05 AM",
		"H:m:s.fff":            "9:5:7.123",
		"ss.FFFFFFF":           "07.123456",
		"'at' HH\\h zzz K":     "at 09h +00:00 Z",
		`"day" d`:              "day 31",
		"yyyyy y z zz t 'x":    "02026 2026 +0 +00 A x",
		"ffffffffff MMM ddd\\": "1234560 Jan Sat",
		"":                     "",
	} {
		if got, err := FormatTimestamp(moment, layout); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", layout, got, err, want)
		}
	}
	evening := time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)
	if got, _ := FormatTimestamp(evening, "hh tt"); got != "12 PM" {
		t.Error(got)
	}
	if got, _ := FormatTimestamp(evening.Add(-12*time.Hour), "h t"); got != "12 A" {
		t.Error(got)
	}
}

func TestAStandardFormatNotModelledIsRefused(t *testing.T) {
	if _, err := FormatTimestamp(moment, "D"); err == nil || err.Error() != "date format not modelled: 'D'" {
		t.Errorf("%v", err)
	}
}

func TestTimesShiftByAnyUnitTheEngineHas(t *testing.T) {
	for _, test := range []struct {
		amount int64
		unit   string
		want   string
	}{
		{90, "Second", "2026-01-31T09:06:37"},
		{-5, "Minutes", "2026-01-31T09:00:07"},
		{2, "Hour", "2026-01-31T11:05:07"},
		{1, "Day", "2026-02-01T09:05:07"},
		{1, "Week", "2026-02-07T09:05:07"},
		{1, "Month", "2026-02-28T09:05:07"}, // the 31st has no February: its last day
		{-13, "Month", "2024-12-31T09:05:07"},
		{2, "year", "2028-01-31T09:05:07"},
		{25, "MONTHS", "2028-02-29T09:05:07"},
	} {
		moved, err := ShiftTimestamp(moment, test.amount, test.unit)
		if err != nil {
			t.Errorf("%d %s: %v", test.amount, test.unit, err)
			continue
		}
		if got, _ := FormatTimestamp(moved, "s"); got != test.want {
			t.Errorf("%d %s: %s, want %s", test.amount, test.unit, got, test.want)
		}
	}
}

func TestAShiftTheEngineRefusesIsRefused(t *testing.T) {
	for name, test := range map[string]struct {
		amount any
		unit   string
		want   string
	}{
		"fraction":      {1.5, "Day", "a time interval is a whole number, not 1.5"},
		"boolean":       {true, "Day", "a time interval is a whole number, not True"},
		"unit":          {1, "Fortnight", "a time unit is Second, Minute, Hour, Day, Week, Month or Year: 'Fortnight'"},
		"year too late": {8000, "Year", "year 10026 is out of range"},
		"too far":       {json.Number("4000000"), "Days", "OverflowError: date value out of range"},
		"far too far":   {json.Number("1000000000"), "Days", "OverflowError: days=1000000000; must have magnitude <= 999999999"},
		"beyond count":  {json.Number("1000000000000"), "Days", "OverflowError: Python int too large to convert to C int"},
		"beyond years":  {json.Number("1000000000000"), "Years", "OverflowError: Python int too large to convert to C int"},
		"before time":   {-800000, "Days", "OverflowError: date value out of range"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ShiftTimestamp(moment, test.amount, test.unit); err == nil || err.Error() != test.want {
				t.Errorf("%v, want %s", err, test.want)
			}
		})
	}
}

func TestTheStartOfAnHourDayAndMonth(t *testing.T) {
	var got []string
	for _, unit := range []string{"hour", "day", "month"} {
		text, _ := FormatTimestamp(StartOf(moment, unit), "s")
		got = append(got, text)
	}
	if want := "2026-01-31T09:00:00 2026-01-31T00:00:00 2026-01-01T00:00:00"; strings.Join(got, " ") != want {
		t.Errorf("%v", got)
	}
}
