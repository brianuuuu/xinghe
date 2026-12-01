package store

import "github.com/brianuuuu/xinghe/internal/domain"

func MemberHandles(r ReadRepository, body string) ([]domain.MemberHandle, error) {
	if len(domain.DirectedMentions(body)) == 0 {
		return nil, nil
	}
	var handles []domain.MemberHandle
	q := domain.ListQuery{Kind: domain.ListMembers, Limit: 200}
	for {
		page, err := r.List(q)
		if err != nil {
			return nil, err
		}
		for _, member := range page.Members {
			handles = append(handles, domain.MemberHandle{ID: member.ID, Name: member.Name})
		}
		if page.NextCursor == "" {
			return handles, nil
		}
		q.Cursor = page.NextCursor
	}
}
