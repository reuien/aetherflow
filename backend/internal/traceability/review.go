package traceability

type Origin string
type ReviewStatus string

const (
	Explicit    Origin       = "explicit"
	Inferred    Origin       = "inferred"
	Pending     ReviewStatus = "pending"
	Confirmed   ReviewStatus = "confirmed"
	Invalidated ReviewStatus = "invalidated"
)

// Review is evidence about one link within the supplied design revision.
// An inferred candidate can be confirmed without losing its provenance.
type Review struct {
	DesignID           string       `json:"design_id" yaml:"design_id"`
	DesignVersion      int          `json:"design_version" yaml:"design_version"`
	RequirementVersion int          `json:"requirement_version" yaml:"requirement_version"`
	Link               Link         `json:"link" yaml:"link"`
	Origin             Origin       `json:"origin" yaml:"origin"`
	Status             ReviewStatus `json:"status" yaml:"status"`
}

func (r Review) Valid() bool {
	return r.DesignID != "" && r.DesignVersion > 0 && r.RequirementVersion > 0 && (r.Origin == Explicit || r.Origin == Inferred) && (r.Status == Pending || r.Status == Confirmed || r.Status == Invalidated)
}
