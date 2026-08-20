package service

import (
	"fmt"
	"time"

	"softweb/internal/database"
	"softweb/internal/model"
)

type CategoryService struct {
	db *database.DB
}

func NewCategoryService(db *database.DB) *CategoryService {
	return &CategoryService{db: db}
}

func (s *CategoryService) List(onlyActive bool) ([]*model.Category, error) {
	query := "SELECT id, name, sort, status, create_time FROM tool_category"
	if onlyActive {
		query += " WHERE status = 1"
	}
	query += " ORDER BY sort ASC, id ASC"

	rows, err := s.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query categories: %w", err)
	}
	defer rows.Close()

	list := make([]*model.Category, 0)
	for rows.Next() {
		var c model.Category
		var createTimeStr string
		if err := rows.Scan(&c.ID, &c.Name, &c.Sort, &c.Status, &createTimeStr); err != nil {
			return nil, err
		}
		c.CreateTime, _ = time.Parse("2006-01-02 15:04:05", createTimeStr)
		list = append(list, &c)
	}
	return list, nil
}

func (s *CategoryService) Create(name string, sort int, status int) (*model.Category, error) {
	res, err := s.db.Exec("INSERT INTO tool_category (name, sort, status) VALUES (?, ?, ?)", name, sort, status)
	if err != nil {
		return nil, fmt.Errorf("failed to create category: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &model.Category{
		ID:         id,
		Name:       name,
		Sort:       sort,
		Status:     status,
		CreateTime: time.Now(),
	}, nil
}

func (s *CategoryService) Update(id int64, name string, sort int, status int) error {
	_, err := s.db.Exec("UPDATE tool_category SET name = ?, sort = ?, status = ? WHERE id = ?", name, sort, status, id)
	return err
}

func (s *CategoryService) Delete(id int64) error {
	// Check if any software is bound to this category
	var count int
	err := s.db.QueryRow("SELECT COUNT(*) FROM tool_software WHERE category_id = ?", id).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("该分类下存在 %d 个软件，请先删除或转移软件后再删除分类", count)
	}

	_, err = s.db.Exec("DELETE FROM tool_category WHERE id = ?", id)
	return err
}
