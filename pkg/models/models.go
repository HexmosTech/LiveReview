package models

import (
	"encoding/json"
	"strings"
	"time"
)

// Multi-tenancy models

// Org represents an organization (top-level tenant)
type Org struct {
	ID               int64     `json:"id" db:"id"`
	Name             string    `json:"name" db:"name"`
	Description      *string   `json:"description" db:"description"`
	IsActive         bool      `json:"is_active" db:"is_active"`
	CreatedAt        time.Time `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time `json:"updated_at" db:"updated_at"`
	CreatedByUserID  *int64    `json:"created_by_user_id,omitempty" db:"created_by_user_id"`
	Settings         string    `json:"settings,omitempty" db:"settings"`
	SubscriptionPlan *string   `json:"subscription_plan,omitempty" db:"subscription_plan"`
	MaxUsers         *int      `json:"max_users,omitempty" db:"max_users"`
}

// OrgWithRole extends Org with the user's role in that organization
type OrgWithRole struct {
	Org
	RoleName         string  `json:"role_name"`
	CreatorEmail     *string `json:"creator_email,omitempty"`
	CreatorFirstName *string `json:"creator_first_name,omitempty"`
	CreatorLastName  *string `json:"creator_last_name,omitempty"`
	// User's plan in this organization (cloud mode)
	PlanType         *string    `json:"plan_type,omitempty"`
	LicenseExpiresAt *time.Time `json:"license_expires_at,omitempty"`
}

// OrgAnalytics contains analytics data for an organization
type OrgAnalytics struct {
	OrgID          int64            `json:"org_id"`
	TotalMembers   int64            `json:"total_members"`
	MembersByRole  map[string]int64 `json:"members_by_role"`
	RecentActivity int64            `json:"recent_activity"`
}

// User represents a user who can belong to multiple orgs
type User struct {
	ID                    int64      `json:"id" db:"id"`
	Email                 string     `json:"email" db:"email"`
	PasswordHash          string     `json:"-" db:"password_hash"` // Never expose password hash in JSON
	FirstName             *string    `json:"first_name,omitempty" db:"first_name"`
	LastName              *string    `json:"last_name,omitempty" db:"last_name"`
	IsActive              bool       `json:"is_active" db:"is_active"`
	LastLoginAt           *time.Time `json:"last_login_at,omitempty" db:"last_login_at"`
	CreatedAt             time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at" db:"updated_at"`
	CreatedByUserID       *int64     `json:"created_by_user_id,omitempty" db:"created_by_user_id"`
	PasswordResetRequired bool       `json:"password_reset_required" db:"password_reset_required"`
	DefaultOrgID          *int64     `json:"default_org_id,omitempty" db:"default_org_id"`
	// ReviewLevel is the seniority dial gating auto-approve eligibility
	// (docs/risk-policy-engine.md §1). Default 1; owners bump it per user.
	ReviewLevel int `json:"review_level" db:"review_level"`
}

// FullName returns the user's display name (first + last name), falling back to
// email when no name is set.
func (u *User) FullName() string {
	var parts []string
	if u.FirstName != nil && *u.FirstName != "" {
		parts = append(parts, *u.FirstName)
	}
	if u.LastName != nil && *u.LastName != "" {
		parts = append(parts, *u.LastName)
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	return u.Email
}

// UserWithRole extends User with role information for a specific organization
type UserWithRole struct {
	User
	Role                   string     `json:"role"`
	RoleID                 int64      `json:"role_id"`
	OrgID                  int64      `json:"org_id"`
	PlanType               string     `json:"plan_type"`
	LicenseExpiresAt       *time.Time `json:"license_expires_at,omitempty"`
	ActiveSubscriptionID   *int64     `json:"active_subscription_id,omitempty"`
	RazorpaySubscriptionID *string    `json:"razorpay_subscription_id,omitempty"`
	OnboardingAPIKey       string     `json:"onboarding_api_key,omitempty"`
}

// UserProfile represents user profile information for self-service updates
type UserProfile struct {
	ID        int64   `json:"id"`
	Email     string  `json:"email"`
	FirstName *string `json:"first_name,omitempty"`
	LastName  *string `json:"last_name,omitempty"`
}

// Role represents a role definition (super_admin, owner, member)
type Role struct {
	ID        int64     `json:"id" db:"id"`
	Name      string    `json:"name" db:"name"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// UserRole represents the junction table: users ↔ roles within orgs
type UserRole struct {
	UserID    int64     `json:"user_id" db:"user_id"`
	RoleID    int64     `json:"role_id" db:"role_id"`
	OrgID     int64     `json:"org_id" db:"org_id"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// UserOrgInfo combines user info with their role in a specific org
type UserOrgInfo struct {
	User     *User     `json:"user"`
	Role     *Role     `json:"role"`
	Org      *Org      `json:"org"`
	JoinedAt time.Time `json:"joined_at"`
}

// Role constants
const (
	RoleSuperAdmin = "super_admin"
	RoleOwner      = "owner"
	RoleMember     = "member"
)

// InstanceDetails represents system-wide instance configuration
type InstanceDetails struct {
	ID            int
	DomainName    string
	AdminPassword string
	CreatedAt     string
	UpdatedAt     string
}

// CodeDiff represents a code diff from a merge/pull request
type CodeDiff struct {
	FilePath    string
	OldContent  string
	NewContent  string
	Hunks       []DiffHunk
	CommitID    string
	FileType    string
	IsDeleted   bool
	IsNew       bool
	IsRenamed   bool
	OldFilePath string // Only set if IsRenamed is true
}

// DiffHunk represents a single chunk of changes in a diff
type DiffHunk struct {
	OldStartLine int
	OldLineCount int
	NewStartLine int
	NewLineCount int
	Content      string
}

// ReviewResult contains the overall review result including summary and specific comments
type ReviewResult struct {
	Summary          string           // High-level summary of what the diff is about
	Comments         []*ReviewComment // External comments to be posted to the platform
	InternalComments []*ReviewComment // Internal comments used for synthesis only
	Quiz             []QuizQuestion   // Optional: 5-question comprehension quiz for this PR, nil if none was generated
	// DiffClassification is the diff-level semantic classification the review
	// LLM emits alongside findings (docs/risk-policy-engine.md §5). Nil for
	// CLI/legacy reviews and for degraded responses where the field was absent.
	DiffClassification *DiffClassification
}

// DiffClassification is the closed-taxonomy diff-level classification used by
// the auto-approve policy's LLM gate: Class is one of the values enumerated in
// prompts.DiffClassificationTaxonomy, Confidence is 0-10.
type DiffClassification struct {
	Class      string `json:"class"`
	Confidence int    `json:"confidence"`
}

// QuizQuestion is one multiple-choice question in a review's comprehension
// quiz. Generated as an additional part of the same summary-synthesis LLM
// call (see internal/batch.splitSummaryAndQuiz) — never a separate call.
// The JSON tags here are the exact shape the LLM is prompted to produce
// (prompts.QuizJSONStructureExample), so the same struct round-trips
// unchanged from LLM output -> DB metadata -> HTTP API response.
type QuizQuestion struct {
	Type         string   `json:"type"`
	Question     string   `json:"question"`
	Options      []string `json:"options"`
	CorrectIndex int      `json:"correctIndex"`
	Explanation  string   `json:"explanation,omitempty"`
}

// ReviewComment represents a single comment from the AI review or static analysis tools
type ReviewComment struct {
	FilePath      string          `json:"file_path,omitempty"`
	Line          int             `json:"line,omitempty"`
	Content       string          `json:"content,omitempty"`
	Severity      CommentSeverity `json:"severity,omitempty"`
	Confidence    string          `json:"confidence,omitempty"`
	Type          string          `json:"type,omitempty"`
	Category      string          `json:"category,omitempty"`
	Subcategory   string          `json:"subcategory,omitempty"`
	Suggestions   []string        `json:"suggestions,omitempty"`
	IsDeletedLine bool            `json:"is_deleted_line,omitempty"` // True if comment is on a deleted line (old_line) rather than new_line
	IsInternal    bool            `json:"is_internal,omitempty"`     // True if comment is for internal synthesis only, false if it should be posted to user
	Source         string `json:"source,omitempty"`
	ToolName       string `json:"tool_name,omitempty"`
	ToolCategory   string `json:"tool_category,omitempty"`
	RuleID         string `json:"rule_id,omitempty"`
	DeliveryStatus string `json:"delivery_status,omitempty"`

	// CWE holds the weakness IDs the model reported for a security finding.
	// SecurityRefs are the standard controls those CWEs map to, resolved
	// server-side against the standards enabled for the repo/org.
	CWE          []int         `json:"cwe,omitempty"`
	SecurityRefs []SecurityRef `json:"security_refs,omitempty"`
}

// UnmarshalJSON supports unmarshaling from both snake_case and PascalCase/camelCase JSON keys.
func (r *ReviewComment) UnmarshalJSON(data []byte) error {
	if r == nil {
		return nil
	}
	type Alias ReviewComment
	aux := &struct {
		*Alias
		FilePathAlt     string `json:"FilePath"`
		FilePathAlt2    string `json:"filePath"`
		ToolNameAlt     string `json:"ToolName"`
		ToolNameAlt2    string `json:"toolName"`
		ToolCategoryAlt string `json:"ToolCategory"`
		ToolCategoryAlt2 string `json:"toolCategory"`
		IsDeletedAlt    bool   `json:"IsDeletedLine"`
		IsInternalAlt   bool   `json:"IsInternal"`
		ContentAlt      string `json:"Content"`
		LineAlt         int    `json:"Line"`
		SeverityAlt     string `json:"Severity"`
		CategoryAlt     string `json:"Category"`
		SubcatAlt       string `json:"Subcategory"`
		ConfidenceAlt   string `json:"Confidence"`
		TypeAlt         string `json:"Type"`
		SourceAlt       string `json:"Source"`
	}{
		Alias: (*Alias)(r),
	}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	if r.ToolCategory == "" {
		if aux.ToolCategoryAlt != "" {
			r.ToolCategory = aux.ToolCategoryAlt
		} else if aux.ToolCategoryAlt2 != "" {
			r.ToolCategory = aux.ToolCategoryAlt2
		}
	}
	if r.FilePath == "" {
		if aux.FilePathAlt != "" {
			r.FilePath = aux.FilePathAlt
		} else if aux.FilePathAlt2 != "" {
			r.FilePath = aux.FilePathAlt2
		}
	}
	if r.ToolName == "" {
		if aux.ToolNameAlt != "" {
			r.ToolName = aux.ToolNameAlt
		} else if aux.ToolNameAlt2 != "" {
			r.ToolName = aux.ToolNameAlt2
		}
	}
	if r.Content == "" && aux.ContentAlt != "" {
		r.Content = aux.ContentAlt
	}
	if r.Line == 0 && aux.LineAlt != 0 {
		r.Line = aux.LineAlt
	}
	if r.Severity == "" && aux.SeverityAlt != "" {
		r.Severity = CommentSeverity(aux.SeverityAlt)
	}
	if r.Category == "" && aux.CategoryAlt != "" {
		r.Category = aux.CategoryAlt
	}
	if r.Subcategory == "" && aux.SubcatAlt != "" {
		r.Subcategory = aux.SubcatAlt
	}
	if r.Confidence == "" && aux.ConfidenceAlt != "" {
		r.Confidence = aux.ConfidenceAlt
	}
	if r.Type == "" && aux.TypeAlt != "" {
		r.Type = aux.TypeAlt
	}
	if r.Source == "" && aux.SourceAlt != "" {
		r.Source = aux.SourceAlt
	}
	if !r.IsDeletedLine && aux.IsDeletedAlt {
		r.IsDeletedLine = aux.IsDeletedAlt
	}
	if !r.IsInternal && aux.IsInternalAlt {
		r.IsInternal = aux.IsInternalAlt
	}
	return nil
}

// CommentSeverity represents the severity level of a review comment
type CommentSeverity string

const (
	SeverityInfo     CommentSeverity = "info"
	SeverityWarning  CommentSeverity = "warning"
	SeverityCritical CommentSeverity = "critical"
)

type SMTPSettings struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	Sender     string `json:"sender"`
	SenderName string `json:"sender_name"`
	SkipTLS    bool   `json:"skip_tls"`
}
