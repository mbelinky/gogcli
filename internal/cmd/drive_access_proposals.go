package cmd

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/api/drive/v3"
	gapi "google.golang.org/api/googleapi"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

const driveAccessProposalFields = "nextPageToken,accessProposals(fileId,proposalId,requesterEmailAddress,recipientEmailAddress,rolesAndViews,requestMessage,createTime)"

type DriveAccessProposalsCmd struct {
	List    DriveAccessProposalsListCmd    `cmd:"" name:"list" aliases:"ls" help:"List pending access requests on a file or folder"`
	Resolve DriveAccessProposalsResolveCmd `cmd:"" name:"resolve" help:"Accept or deny a pending access request"`
}

type DriveAccessProposalsListCmd struct {
	FileID string `arg:"" name:"fileId" help:"File or folder ID"`
	Max    int64  `name:"max" aliases:"limit" help:"Max results" default:"100"`
	Page   string `name:"page" aliases:"cursor" help:"Page token"`
	All    bool   `name:"all" aliases:"all-pages,allpages" help:"Fetch all pages"`
}

func (c *DriveAccessProposalsListCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	fileID := strings.TrimSpace(c.FileID)
	if fileID == "" {
		return usage("empty fileId")
	}
	if c.Max <= 0 {
		return usage("max must be > 0")
	}

	_, svc, err := requireDriveService(ctx, flags)
	if err != nil {
		return err
	}

	fetch := func(pageToken string) ([]*drive.AccessProposal, string, error) {
		call := svc.Accessproposals.List(fileID).
			PageSize(c.Max).
			Fields(gapi.Field(driveAccessProposalFields)).
			Context(ctx)
		if page := strings.TrimSpace(pageToken); page != "" {
			call = call.PageToken(page)
		}
		resp, callErr := call.Do()
		if callErr != nil {
			return nil, "", callErr
		}
		return resp.AccessProposals, resp.NextPageToken, nil
	}

	proposals, nextPageToken, err := loadPagedItems(c.Page, c.All, fetch)
	if err != nil {
		return err
	}
	if proposals == nil {
		proposals = []*drive.AccessProposal{}
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"fileId":          fileID,
			"accessProposals": proposals,
			"proposalCount":   len(proposals),
			"nextPageToken":   nextPageToken,
		})
	}
	if len(proposals) == 0 {
		u.Err().Println("No pending access requests")
		return nil
	}

	w, flush := tableWriter(ctx)
	defer flush()
	fmt.Fprintln(w, "ID\tREQUESTER\tRECIPIENT\tROLE\tCREATED\tMESSAGE")
	for _, proposal := range proposals {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			proposal.ProposalId,
			sanitizeTab(proposal.RequesterEmailAddress),
			sanitizeTab(proposal.RecipientEmailAddress),
			driveAccessProposalRoles(proposal),
			formatDateTime(proposal.CreateTime),
			sanitizeTab(proposal.RequestMessage),
		)
	}
	printNextPageHintWithAll(u, nextPageToken, "--all/--all-pages")
	return nil
}

func driveAccessProposalRoles(proposal *drive.AccessProposal) string {
	roles := make([]string, 0, len(proposal.RolesAndViews))
	for _, item := range proposal.RolesAndViews {
		if item == nil || strings.TrimSpace(item.Role) == "" {
			continue
		}
		role := item.Role
		if item.View != "" {
			role += ":" + item.View
		}
		roles = append(roles, role)
	}
	if len(roles) == 0 {
		return "-"
	}
	return strings.Join(roles, ",")
}

type DriveAccessProposalsResolveCmd struct {
	FileID     string `arg:"" name:"fileId" help:"File or folder ID"`
	ProposalID string `arg:"" name:"proposalId" help:"Access proposal ID"`
	Action     string `name:"action" help:"Resolution: accept|deny" required:""`
	Role       string `name:"role" help:"Granted role for accept: reader|commenter|writer" default:"reader"`
	View       string `name:"view" help:"Optional proposal view (only published is supported)"`
	Notify     bool   `name:"notify" help:"Email the requester with the decision"`
}

func (c *DriveAccessProposalsResolveCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	fileID := strings.TrimSpace(c.FileID)
	proposalID := strings.TrimSpace(c.ProposalID)
	if fileID == "" {
		return usage("empty fileId")
	}
	if proposalID == "" {
		return usage("empty proposalId")
	}

	action := strings.ToLower(strings.TrimSpace(c.Action))
	if action != "accept" && action != "deny" {
		return usage("invalid --action (expected accept|deny)")
	}
	view := strings.TrimSpace(c.View)
	if view != "" && view != "published" {
		return usage("invalid --view (expected published)")
	}

	request := &drive.ResolveAccessProposalRequest{
		Action:           strings.ToUpper(action),
		SendNotification: c.Notify,
		View:             view,
	}
	if action == "accept" {
		role, err := normalizeDrivePermissionRole(c.Role)
		if err != nil {
			return err
		}
		request.Role = []string{role}
	} else if strings.TrimSpace(c.Role) != "" && strings.TrimSpace(c.Role) != drivePermRoleReader {
		return usage("--role is only valid with --action=accept")
	}

	if err := dryRunAndConfirmDestructive(ctx, flags, "drive.access-proposals.resolve", map[string]any{
		"fileId":     fileID,
		"proposalId": proposalID,
		"resolution": request,
	}, fmt.Sprintf("%s access request %s on drive file %s", action, proposalID, fileID)); err != nil {
		return err
	}

	_, svc, err := requireDriveService(ctx, flags)
	if err != nil {
		return err
	}
	if err := svc.Accessproposals.Resolve(fileID, proposalID, request).Context(ctx).Do(); err != nil {
		return err
	}

	return writeResult(ctx, u,
		kv("resolved", true),
		kv("fileId", fileID),
		kv("proposalId", proposalID),
		kv("action", action),
		kv("role", firstString(request.Role)),
		kv("notified", c.Notify),
	)
}

func firstString(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
