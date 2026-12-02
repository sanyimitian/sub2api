package service

import (
	"context"
	"encoding/json"
	"fmt"
)

const DrawingTaskPageSize = 50

type DrawingTask struct {
	DrawingMessage
	ConversationTitle string `json:"conversation_title"`
}

type DrawingTaskPage struct {
	Items      []DrawingTask `json:"items"`
	NextBefore int64         `json:"next_before"`
}

// Tasks lists a user's requests across conversations. Cursor pagination stays
// stable when new requests arrive, and expired requests also match "failed".
func (s *DrawingService) Tasks(ctx context.Context, user int64, status string, before int64) (DrawingTaskPage, error) {
	out := DrawingTaskPage{Items: []DrawingTask{}}
	if before < 0 || (status != "" && status != "processing" && status != "completed" && status != "failed") {
		return out, fmt.Errorf("无效的任务筛选参数")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.seq,m.request,m.model,
		CASE WHEN m.status='processing' AND m.expires_at<=NOW() THEN 'failed' ELSE m.status END,
		CASE WHEN m.status='processing' AND m.expires_at<=NOW() THEN '生成超时，请重试' ELSE m.error END,
		m.created_at,COALESCE((SELECT jsonb_agg(to_jsonb(a)-'user_id' ORDER BY a.created_at,a.position,a.id)
		FROM drawing_assets a WHERE a.user_id=$1 AND a.message_id=m.id),'[]'::jsonb),c.title
		FROM drawing_messages m JOIN drawing_conversations c ON c.id=m.conversation_id AND c.user_id=$1
		WHERE m.user_id=$1 AND ($2='' OR (CASE WHEN m.status='processing' AND m.expires_at<=NOW() THEN 'failed' ELSE m.status END)=$2)
		AND ($3::bigint=0 OR m.seq<$3) ORDER BY m.seq DESC LIMIT 51`, user, status, before)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var task DrawingTask
		var request, assets []byte
		if err := rows.Scan(&task.ID, &task.Seq, &request, &task.Model, &task.Status, &task.Error, &task.CreatedAt, &assets, &task.ConversationTitle); err != nil {
			return out, err
		}
		if err := json.Unmarshal(request, &task.Request); err != nil {
			return out, err
		}
		if err := json.Unmarshal(assets, &task.Assets); err != nil {
			return out, err
		}
		out.Items = append(out.Items, task)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > DrawingTaskPageSize {
		out.Items = out.Items[:DrawingTaskPageSize]
		out.NextBefore = out.Items[len(out.Items)-1].Seq
	}
	return out, nil
}
