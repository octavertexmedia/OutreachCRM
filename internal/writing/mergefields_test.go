package writing

import (
	"reflect"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

func hotel() models.Lead {
	return models.Lead{
		Name: "Ravi", Company: "Lake View Hotel", Source: "MakeMyTrip",
		City: "Udaipur", State: "Rajasthan", Region: "West", Address: "1 Lake Road",
		Pin: "313001", Packages: "lake; heritage", Batch: "hotels-01",
		ContactPage: "https://lakeview.example/contact",
		AttributesJSON: `{"listing_url":"https://listing.example/lake-view","star_rating":"4"}`,
	}
}

func TestEveryLeadColumnMergeField(t *testing.T) {
	cases := map[string]string{
		"{{city}}": "Udaipur", "{{state}}": "Rajasthan", "{{region}}": "West", "{{address}}": "1 Lake Road",
		"{{pin}}": "313001", "{{packages}}": "lake; heritage", "{{batch}}": "hotels-01",
		"{{contact_page}}": "https://lakeview.example/contact", "{{source}}": "MakeMyTrip",
		"{{attr.listing_url}}": "https://listing.example/lake-view", "{{listing_url}}": "https://listing.example/lake-view",
		"{{attr.star_rating}}": "4", "{{ city }}": "Udaipur", "{{CITY}}": "Udaipur",
	}
	for tmpl, want := range cases {
		subj, body := PersonalizeLeadVars(tmpl, "x "+tmpl, hotel(), nil)
		if subj != want || body != "x "+want {
			t.Errorf("%s -> subject %q body %q, want %q", tmpl, subj, body, want)
		}
	}
}

func TestMergeFieldsSurviveSpintax(t *testing.T) {
	tmpl := "{Hi|Hello} {{name}} — {your|the} {{company}} page {{attr.listing_url}} in {{city}}, {{state}} ({{region}}, {{pin}}). " +
		"{Short link|Same link}: {{listing_url}}. {See|Check} {{contact_page}}. {{packages}} / {{batch}} / {{address}}. Unsub {{unsubscribe_url}}"
	for i := 0; i < 30; i++ {
		_, body := PersonalizeLeadVars("s", tmpl, hotel(), map[string]string{"unsubscribe_url": "https://c.example/u/t"})
		if left := UnfilledPlaceholders(body); len(left) > 0 {
			t.Fatalf("left %v in %q", left, body)
		}
		for _, want := range []string{"https://listing.example/lake-view", "Udaipur, Rajasthan (West, 313001)", "https://lakeview.example/contact", "https://c.example/u/t"} {
			if !strings.Contains(body, want) {
				t.Fatalf("missing %q in %q", want, body)
			}
		}
	}
}

func TestEmptyOrUnknownFieldsStayVisible(t *testing.T) {
	l := models.Lead{Name: "A", Company: "Co"} // no city, no attributes
	_, body := PersonalizeLeadVars("s", "In {{city}}: {{listing_url}} {{attr.nope}} {{made_up}} [[FIRST NAME]]", l, nil)
	want := []string{"{{city}}", "{{listing_url}}", "{{attr.nope}}", "{{made_up}}", "[[FIRST NAME]]"}
	if got := UnfilledPlaceholders(body); !reflect.DeepEqual(got, want) {
		t.Fatalf("unfilled = %v, want %v", got, want)
	}
	// Long-standing fallbacks still apply.
	if s, _ := PersonalizeLeadVars("{{name}} {{title}} {{website}}", "", models.Lead{}, nil); s != "there there your site" {
		t.Fatalf("fallbacks changed: %q", s)
	}
}

func TestMissingMergeFieldsChecksEverySpintaxBranch(t *testing.T) {
	l := models.Lead{Name: "A", Company: "Co", City: "Goa"}
	got := MissingMergeFields("{Hi {{name}}|Hey {{name}} in {{city}}}", "{See {{listing_url}}|Visit us} {{unsubscribe_url}} [[X]]", l)
	if !reflect.DeepEqual(got, []string{"{{listing_url}}", "[[X]]"}) {
		t.Fatalf("missing = %v", got)
	}
	if m := MissingMergeFields("{{city}}", "{{attr.listing_url}}", hotel()); len(m) != 0 {
		t.Fatalf("complete lead reported missing %v", m)
	}
}
