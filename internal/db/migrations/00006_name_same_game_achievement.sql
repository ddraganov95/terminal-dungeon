-- +goose Up

UPDATE achievements
SET title = 'Goblin Hat Trick',
    description = 'Kill 3 goblins in the same game'
WHERE code = 'gm_gbl_slyr';
