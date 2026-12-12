package searchprofile

import (
	"regexp"
	"slices"
	"strings"
)

// IndianStateSpec defines an Indian state or union territory, its spelling
// variations/legacy names, and major cities/campuses for query expansion and
// state-level geographic validation.
type IndianStateSpec struct {
	Canonical   string
	Aliases     []string
	MajorCities []string
}

var indianStateSpecs = []IndianStateSpec{
	// 28 States
	{Canonical: "Andhra Pradesh", Aliases: []string{"andhra pradesh", "andhra"}, MajorCities: []string{"Visakhapatnam", "Vijayawada", "Anantapur", "Bhimavaram", "Tirupati", "Guntur", "Amaravati"}},
	{Canonical: "Arunachal Pradesh", Aliases: []string{"arunachal pradesh", "arunachal"}, MajorCities: []string{"Itanagar", "Naharlagun"}},
	{Canonical: "Assam", Aliases: []string{"assam"}, MajorCities: []string{"Guwahati", "Silchar", "Dibrugarh", "Jorhat", "Tezpur"}},
	{Canonical: "Bihar", Aliases: []string{"bihar"}, MajorCities: []string{"Patna", "Rajgir", "Gaya", "Muzaffarpur", "Bhagalpur"}},
	{Canonical: "Chhattisgarh", Aliases: []string{"chhattisgarh", "chattisgarh", "chhatisgarh"}, MajorCities: []string{"Raipur", "Bhilai", "Bilaspur", "Durg"}},
	{Canonical: "Goa", Aliases: []string{"goa"}, MajorCities: []string{"Panaji", "Margao", "Vasco da Gama", "Mapusa"}},
	{Canonical: "Gujarat", Aliases: []string{"gujarat", "gujrat"}, MajorCities: []string{"Ahmedabad", "Surat", "Vadodara", "Rajkot", "Gandhinagar", "Anand"}},
	{Canonical: "Haryana", Aliases: []string{"haryana"}, MajorCities: []string{"Gurugram", "Gurgaon", "Faridabad", "Sonipat", "Ambala", "Hisar", "Rohtak", "Panipat"}},
	{Canonical: "Himachal Pradesh", Aliases: []string{"himachal pradesh", "himachal"}, MajorCities: []string{"Shimla", "Solan", "Dharamshala", "Mandi"}},
	{Canonical: "Jharkhand", Aliases: []string{"jharkhand"}, MajorCities: []string{"Ranchi", "Jamshedpur", "Dhanbad", "Bokaro"}},
	{Canonical: "Karnataka", Aliases: []string{"karnataka"}, MajorCities: []string{"Bengaluru", "Bangalore", "Mysuru", "Mysore", "Mandya", "Mangalore", "Hubli", "Belagavi"}},
	{Canonical: "Kerala", Aliases: []string{"kerala", "kerela"}, MajorCities: []string{"Kochi", "Thiruvananthapuram", "Trivandrum", "Kozhikode", "Adoor", "Thrissur"}},
	{Canonical: "Madhya Pradesh", Aliases: []string{"madhya pradesh"}, MajorCities: []string{"Bhopal", "Indore", "Jabalpur", "Gwalior", "Ujjain"}},
	{Canonical: "Maharashtra", Aliases: []string{"maharashtra"}, MajorCities: []string{"Mumbai", "Pune", "Nagpur", "Nashik", "Thane", "Navi Mumbai", "Shirpur", "Ratnagiri", "Aurangabad", "Kolhapur"}},
	{Canonical: "Manipur", Aliases: []string{"manipur"}, MajorCities: []string{"Imphal"}},
	{Canonical: "Meghalaya", Aliases: []string{"meghalaya"}, MajorCities: []string{"Shillong"}},
	{Canonical: "Mizoram", Aliases: []string{"mizoram"}, MajorCities: []string{"Aizawl"}},
	{Canonical: "Nagaland", Aliases: []string{"nagaland"}, MajorCities: []string{"Kohima", "Dimapur"}},
	{Canonical: "Odisha", Aliases: []string{"odisha", "orissa"}, MajorCities: []string{"Bhubaneswar", "Cuttack", "Rourkela", "Sambalpur", "Puri"}},
	{Canonical: "Punjab", Aliases: []string{"punjab"}, MajorCities: []string{"Ludhiana", "Mohali", "Amritsar", "Jalandhar", "Patiala", "Mandi Gobindgarh"}},
	{Canonical: "Rajasthan", Aliases: []string{"rajasthan"}, MajorCities: []string{"Jaipur", "Udaipur", "Jodhpur", "Kota", "Pilani", "Ajmer", "Bikaner"}},
	{Canonical: "Sikkim", Aliases: []string{"sikkim"}, MajorCities: []string{"Gangtok"}},
	{Canonical: "Tamil Nadu", Aliases: []string{"tamil nadu", "tamilnadu"}, MajorCities: []string{"Chennai", "Coimbatore", "Tiruchirappalli", "Trichy", "Madurai", "Vellore", "Kelambakkam", "Salem"}},
	{Canonical: "Telangana", Aliases: []string{"telangana", "telengana"}, MajorCities: []string{"Hyderabad", "Warangal", "Secunderabad", "Nizamabad"}},
	{Canonical: "Tripura", Aliases: []string{"tripura"}, MajorCities: []string{"Agartala"}},
	{Canonical: "Uttar Pradesh", Aliases: []string{"uttar pradesh"}, MajorCities: []string{"Noida", "Greater Noida", "Lucknow", "Kanpur", "Agra", "Varanasi", "Meerut", "Moradabad", "Ghaziabad", "Prayagraj"}},
	{Canonical: "Uttarakhand", Aliases: []string{"uttarakhand", "uttaranchal"}, MajorCities: []string{"Dehradun", "Roorkee", "Kashipur", "Haridwar", "Haldwani", "Nainital"}},
	{Canonical: "West Bengal", Aliases: []string{"west bengal", "wb"}, MajorCities: []string{"Kolkata", "Siliguri", "Durgapur", "Howrah", "Asansol", "Barasat", "Narendrapur", "Kalyani", "Salt Lake City", "New Town", "Sonarpur", "Bud Bud"}},
	// 8 Union Territories
	{Canonical: "Andaman and Nicobar Islands", Aliases: []string{"andaman and nicobar islands", "andaman and nicobar", "andaman & nicobar"}, MajorCities: []string{"Port Blair"}},
	{Canonical: "Chandigarh", Aliases: []string{"chandigarh"}, MajorCities: []string{"Chandigarh"}},
	{Canonical: "Dadra and Nagar Haveli and Daman and Diu", Aliases: []string{"dadra and nagar haveli and daman and diu", "dadra and nagar haveli", "dadra & nagar haveli", "daman and diu", "daman & diu"}, MajorCities: []string{"Silvassa", "Daman", "Diu"}},
	{Canonical: "Delhi", Aliases: []string{"nct of delhi", "new delhi", "delhi", "delhi ncr"}, MajorCities: []string{"Delhi", "New Delhi"}},
	{Canonical: "Jammu and Kashmir", Aliases: []string{"jammu and kashmir", "jammu & kashmir", "jammu kashmir", "j&k"}, MajorCities: []string{"Srinagar", "Jammu"}},
	{Canonical: "Ladakh", Aliases: []string{"ladakh"}, MajorCities: []string{"Leh", "Kargil"}},
	{Canonical: "Lakshadweep", Aliases: []string{"lakshadweep"}, MajorCities: []string{"Kavaratti"}},
	{Canonical: "Puducherry", Aliases: []string{"puducherry", "pondicherry"}, MajorCities: []string{"Puducherry", "Pondicherry"}},
}

type compiledStateSpec struct {
	spec    IndianStateSpec
	aliasRe []*regexp.Regexp
	cityRe  []*regexp.Regexp
}

var compiledIndianStates = func() []compiledStateSpec {
	out := make([]compiledStateSpec, 0, len(indianStateSpecs))
	for _, s := range indianStateSpecs {
		cs := compiledStateSpec{spec: s}
		for _, a := range s.Aliases {
			cs.aliasRe = append(cs.aliasRe, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(a)+`\b`))
		}
		for _, c := range s.MajorCities {
			cs.cityRe = append(cs.cityRe, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(c)+`\b`))
		}
		out = append(out, cs)
	}
	return out
}()

// ExtractIndianStates returns canonical Indian state/UT names mentioned in raw.
func ExtractIndianStates(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, cs := range compiledIndianStates {
		for _, re := range cs.aliasRe {
			if re.MatchString(raw) {
				if !slices.Contains(out, cs.spec.Canonical) {
					out = append(out, cs.spec.Canonical)
				}
				break
			}
		}
	}
	return out
}

// CanonicalIndianState normalizes a state name or alias to its canonical name, or "".
func CanonicalIndianState(name string) string {
	t := strings.TrimSpace(name)
	if t == "" {
		return ""
	}
	for _, cs := range compiledIndianStates {
		if strings.EqualFold(t, cs.spec.Canonical) {
			return cs.spec.Canonical
		}
		for _, a := range cs.spec.Aliases {
			if strings.EqualFold(t, a) {
				return cs.spec.Canonical
			}
		}
	}
	return ""
}

// MajorCitiesForState returns known major cities for a canonical or aliased Indian state/UT.
func MajorCitiesForState(state string) []string {
	canon := CanonicalIndianState(state)
	if canon == "" {
		return nil
	}
	for _, s := range indianStateSpecs {
		if s.Canonical == canon {
			return slices.Clone(s.MajorCities)
		}
	}
	return nil
}

// AllIndianMajorCities returns MajorCities across all 28 states + 8 UTs in
// indianStateSpecs order (aliases included; caller may de-dupe).
func AllIndianMajorCities() []string {
	var out []string
	for _, s := range indianStateSpecs {
		out = append(out, s.MajorCities...)
	}
	return out
}

// IndianStateCount returns the number of configured Indian states + UTs.
func IndianStateCount() int { return len(indianStateSpecs) }

// IndianStateForCity maps a known Indian city name (exact, case-insensitive) to its state/UT.
func IndianStateForCity(city string) string {
	t := strings.TrimSpace(city)
	if t == "" {
		return ""
	}
	for _, s := range indianStateSpecs {
		for _, c := range s.MajorCities {
			if strings.EqualFold(t, c) {
				return s.Canonical
			}
		}
	}
	return ""
}

// FindIndianStatesInText returns canonical Indian states/UTs evidenced in text by
// word-boundary matches on state names or major cities.
func FindIndianStatesInText(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var out []string
	for _, cs := range compiledIndianStates {
		matched := false
		for _, re := range cs.aliasRe {
			if re.MatchString(text) {
				matched = true
				break
			}
		}
		if !matched {
			for _, re := range cs.cityRe {
				if re.MatchString(text) {
					matched = true
					break
				}
			}
		}
		if matched && !slices.Contains(out, cs.spec.Canonical) {
			out = append(out, cs.spec.Canonical)
		}
	}
	return out
}
