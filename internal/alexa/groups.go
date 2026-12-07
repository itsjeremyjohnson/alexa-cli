package alexa

import (
	"context"
	"encoding/json"
	"fmt"
)

// Group is a device group (an Alexa room). MemberNames runs parallel to
// Members and holds "" for a member that has no name in the response.
type Group struct {
	ID          string
	Name        string
	Members     []string
	MemberNames []string
}

type wireText struct {
	Value struct {
		Text flexString `json:"text"`
	} `json:"value"`
}

type wireGroup struct {
	ID            flexString `json:"id"`
	FriendlyName  wireText   `json:"friendlyName"`
	MemberDevices struct {
		Items []struct {
			ID                 flexString `json:"id"`
			FriendlyNameObject wireText   `json:"friendlyNameObject"`
		} `json:"items"`
	} `json:"memberDevices"`
}

func (w wireGroup) group() Group {
	g := Group{ID: string(w.ID), Name: string(w.FriendlyName.Value.Text)}
	for _, m := range w.MemberDevices.Items {
		g.Members = append(g.Members, string(m.ID))
		g.MemberNames = append(g.MemberNames, string(m.FriendlyNameObject.Value.Text))
	}
	return g
}

// Groups runs listDeviceGroups and returns the groups plus the raw "data".
func (c *Client) Groups(ctx context.Context) ([]Group, json.RawMessage, error) {
	data, err := c.GraphQL(ctx, "listDeviceGroups", queryListDeviceGroups, nil)
	if err != nil {
		return nil, nil, err
	}
	var resp struct {
		ListDeviceGroups struct {
			DeviceGroups []wireGroup `json:"deviceGroups"`
		} `json:"listDeviceGroups"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, data, fmt.Errorf("graphql listDeviceGroups: unexpected response shape: %w", err)
	}
	out := make([]Group, 0, len(resp.ListDeviceGroups.DeviceGroups))
	for _, w := range resp.ListDeviceGroups.DeviceGroups {
		out = append(out, w.group())
	}
	return out, data, nil
}

// CreatedGroupID returns the new group's id from CreateGroup's result.
func CreatedGroupID(data json.RawMessage) string {
	return str(field(data, "createDeviceGroup", "deviceGroup", "id"))
}

// CreateGroup creates a group named name holding members (which may be
// empty). A nil error means the result carries the new group's id.
func (c *Client) CreateGroup(ctx context.Context, name string, members []string) (json.RawMessage, error) {
	if members == nil {
		members = []string{}
	}
	return c.mutate(ctx, "createDeviceGroup", mutationCreateDeviceGroup,
		map[string]any{"friendlyName": name, "memberDeviceIds": members},
		"createDeviceGroup", "deviceGroup", "id")
}

// RenameGroup sets a group's friendly name.
func (c *Client) RenameGroup(ctx context.Context, groupID, name string) (json.RawMessage, error) {
	return c.mutate(ctx, "updateDeviceGroupFriendlyName", mutationUpdateDeviceGroupFriendlyName,
		map[string]any{"deviceGroupId": groupID, "friendlyName": name}, "updateDeviceGroup", "deviceGroup", "id")
}

// AddToGroup adds members to a group.
func (c *Client) AddToGroup(ctx context.Context, groupID string, members []string) (json.RawMessage, error) {
	return c.mutate(ctx, "addDevicesToGroup", mutationAddDevicesToGroup, memberVars(groupID, members), "updateDeviceGroup", "deviceGroup", "id")
}

// RemoveFromGroup removes members from a group.
func (c *Client) RemoveFromGroup(ctx context.Context, groupID string, members []string) (json.RawMessage, error) {
	return c.mutate(ctx, "removeDeviceFromGroup", mutationRemoveDeviceFromGroup, memberVars(groupID, members), "updateDeviceGroup", "deviceGroup", "id")
}

// ReplaceGroupMembers sets a group's members to exactly members; an empty
// list empties the group.
func (c *Client) ReplaceGroupMembers(ctx context.Context, groupID string, members []string) (json.RawMessage, error) {
	return c.mutate(ctx, "replaceDevicesInGroup", mutationReplaceDevicesInGroup, memberVars(groupID, members), "updateDeviceGroup", "deviceGroup", "id")
}

// DeleteGroup deletes a group. Its devices stay on the account.
func (c *Client) DeleteGroup(ctx context.Context, groupID string) (json.RawMessage, error) {
	return c.mutate(ctx, "deleteDeviceGroup", mutationDeleteDeviceGroup, map[string]any{"deviceGroupId": groupID}, "deleteDeviceGroup", "deviceGroupId")
}

func memberVars(groupID string, members []string) map[string]any {
	if members == nil {
		members = []string{}
	}
	return map[string]any{"deviceGroupId": groupID, "memberDeviceIds": members}
}
