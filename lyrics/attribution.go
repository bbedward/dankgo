package lyrics

import "cmp"

// Attribution credits the source of a Result. Text is the wording the source asks for, if any.
// Contributor is the person who submitted the lyrics, when the source credits one.
type Attribution struct {
	Name           string `json:"name"`
	URL            string `json:"url"`
	Text           string `json:"text,omitempty"`
	Contributor    string `json:"contributor,omitempty"`
	ContributorURL string `json:"contributor_url,omitempty"`
}

func (a Attribution) with(credit Attribution) Attribution {
	return Attribution{
		Name:           cmp.Or(credit.Name, a.Name),
		URL:            cmp.Or(credit.URL, a.URL),
		Text:           cmp.Or(credit.Text, a.Text),
		Contributor:    cmp.Or(credit.Contributor, a.Contributor),
		ContributorURL: cmp.Or(credit.ContributorURL, a.ContributorURL),
	}
}
