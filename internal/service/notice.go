package service

import (
	"fmt"
	"time"

	"softweb/internal/database"
	"softweb/internal/model"
)

type NoticeService struct {
	db *database.DB
}

func NewNoticeService(db *database.DB) *NoticeService {
	return &NoticeService{db: db}
}

func (s *NoticeService) List(onlyActive bool) ([]*model.Notice, error) {
	query := "SELECT id, content, status, create_time FROM tool_notice"
	if onlyActive {
		query += " WHERE status = 1"
	}
	query += " ORDER BY id DESC"

	rows, err := s.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query notices: %w", err)
	}
	defer rows.Close()

	list := make([]*model.Notice, 0)
	for rows.Next() {
		var n model.Notice
		var createTimeStr string
		if err := rows.Scan(&n.ID, &n.Content, &n.Status, &createTimeStr); err != nil {
			return nil, err
		}
		n.CreateTime, _ = time.Parse("2006-01-02 15:04:05", createTimeStr)
		list = append(list, &n)
	}
	return list, nil
}

func (s *NoticeService) Create(content string, status int) (*model.Notice, error) {
	res, err := s.db.Exec("INSERT INTO tool_notice (content, status) VALUES (?, ?)", content, status)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &model.Notice{
		ID:         id,
		Content:    content,
		Status:     status,
		CreateTime: time.Now(),
	}, nil
}

func (s *NoticeService) Update(id int64, content string, status int) error {
	_, err := s.db.Exec("UPDATE tool_notice SET content = ?, status = ? WHERE id = ?", content, status, id)
	return err
}

func (s *NoticeService) Delete(id int64) error {
	_, err := s.db.Exec("DELETE FROM tool_notice WHERE id = ?", id)
	return err
}
