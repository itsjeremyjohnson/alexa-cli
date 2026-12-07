package alexa

import "testing"

func TestResolveDevice(t *testing.T) {
	home := &Home{
		Endpoints: []Endpoint{
			{EndpointID: "amzn1.alexa.endpoint.lamp", ID: "lamp", Name: "Kitchen Lamp", ApplianceID: "AAA_lamp"},
			{EndpointID: "amzn1.alexa.endpoint.plug", Name: "Coffee Plug"},
			{EndpointID: "amzn1.alexa.endpoint.echo", Name: "Kitchen Echo", SerialNumber: "G090XX"},
			{EndpointID: "amzn1.alexa.endpoint.hall", Name: "Hall"},
			{EndpointID: "amzn1.alexa.endpoint.a", Name: "Lamp A", ApplianceID: "SHARED"},
			{EndpointID: "amzn1.alexa.endpoint.b", Name: "Lamp B", ApplianceID: "SHARED"},
		},
		AlexaDevices: []AlexaDevice{
			{AccountName: "Jeremy's Echo Dot", SerialNumber: "G090XX"},
			{AccountName: "Hall Echo", SerialNumber: "G0HALL"},
			{AccountName: "Bedroom Fire TV", SerialNumber: "G0FIRE"},
			{AccountName: "Plug", SerialNumber: "G0PLUG"},
		},
	}
	devs := home.Devices()
	for _, tc := range []struct {
		arg  string
		mode Mode
		// want is "endpoint id/serial" of the result, "as-given" for an
		// unlisted id, or the error.
		want string
	}{
		{"amzn1.alexa.endpoint.lamp", MatchExact, "amzn1.alexa.endpoint.lamp/"},
		{"lamp", MatchExact, "amzn1.alexa.endpoint.lamp/"},     // the endpoint's id alias
		{"AAA_lamp", MatchExact, "amzn1.alexa.endpoint.lamp/"}, // its appliance id
		{"KITCHEN LAMP", MatchExact, "amzn1.alexa.endpoint.lamp/"},
		{"coffee", MatchSubstring, "amzn1.alexa.endpoint.plug/"},
		{"coffee", MatchExact, "\"coffee\" is not an exact device id or name; this command needs one. Names containing it:\n  amzn1.alexa.endpoint.plug  Coffee Plug"},
		// An endpoint and the Alexa device with its serial are one device,
		// named by either name or the serial.
		{"G090XX", MatchExact, "amzn1.alexa.endpoint.echo/G090XX"},
		{"jeremy's echo dot", MatchExact, "amzn1.alexa.endpoint.echo/G090XX"},
		{"kitchen echo", MatchSubstring, "amzn1.alexa.endpoint.echo/G090XX"},
		// An exact name anywhere beats a partial one anywhere.
		{"Hall", MatchSubstring, "amzn1.alexa.endpoint.hall/"},
		{"Hall", MatchExact, "amzn1.alexa.endpoint.hall/"},
		{"plug", MatchExact, "/G0PLUG"},
		{"fire tv", MatchSubstring, "/G0FIRE"},
		{"kitchen", MatchSubstring, "\"kitchen\" matches 2 devices; use an id or a longer name:\n  amzn1.alexa.endpoint.echo  Kitchen Echo, Alexa device \"Jeremy's Echo Dot\"\n  amzn1.alexa.endpoint.lamp  Kitchen Lamp"},
		{"echo", MatchSubstring, "\"echo\" matches 2 devices; use an id or a longer name:\n  G0HALL  Hall Echo (Alexa device)\n  amzn1.alexa.endpoint.echo  Kitchen Echo, Alexa device \"Jeremy's Echo Dot\""},
		{"SHARED", MatchSubstring, "id \"SHARED\" is shared by 2 devices; pass one of their own ids:\n  amzn1.alexa.endpoint.a  Lamp A\n  amzn1.alexa.endpoint.b  Lamp B"},
		{"amzn1.alexa.endpoint.hidden", MatchExact, "as-given"},
		{"garage", MatchSubstring, "no device matches \"garage\""},
	} {
		d, err := ResolveDevice(tc.arg, devs, tc.mode)
		got := ""
		switch {
		case err != nil:
			got = err.Error()
		case d.Endpoint != nil && d.Endpoint.Name == "" && d.Alexa == nil:
			got = "as-given"
		default:
			if d.Endpoint != nil {
				got = d.Endpoint.Key()
			}
			got += "/"
			if d.Alexa != nil {
				got += d.Alexa.SerialNumber
			}
		}
		if got != tc.want {
			t.Errorf("ResolveDevice(%q, mode %d) = %q, want %q", tc.arg, tc.mode, got, tc.want)
		}
	}
}

func TestResolveGroup(t *testing.T) {
	groups := []Group{{ID: "g1", Name: "Kitchen"}, {ID: "g2", Name: "Kitchen Nook"}, {ID: "g3", Name: "Living Room"},
		{ID: "g4", Name: "Upstairs Bath"}, {ID: "g5", Name: "Downstairs Bath"}}
	for _, tc := range []struct {
		arg  string
		mode Mode
		want string
	}{
		{"g2", MatchExact, "g2"},
		{"KITCHEN", MatchSubstring, "g1"},
		{"living", MatchSubstring, "g3"},
		{"nook", MatchSubstring, "g2"},
		{"living", MatchExact, "\"living\" is not an exact group id or name; this command needs one. Names containing it:\n  g3  Living Room"},
		{"bath", MatchSubstring, "\"bath\" matches 2 groups; use an id or a longer name:\n  g4  Upstairs Bath\n  g5  Downstairs Bath"},
		{"amzn1.alexa.group.unlisted", MatchSubstring, "amzn1.alexa.group.unlisted"},
		{"garage", MatchSubstring, "no group matches \"garage\""},
	} {
		g, err := ResolveGroup(tc.arg, groups, tc.mode)
		got := g.ID
		if err != nil {
			got = err.Error()
		}
		if got != tc.want {
			t.Errorf("ResolveGroup(%q, mode %d) = %q, want %q", tc.arg, tc.mode, got, tc.want)
		}
	}
}
