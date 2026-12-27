// Package domain contient la logique metier de vie-etu :
// entites, regles de gestion et services applicatifs.
//
// Ce package est le coeur de l'application : il ne depend ni de HTTP
// ni de Postgres. Les handlers (internal/httpapi) et l'acces aux
// donnees (internal/database) s'adaptent a lui, jamais l'inverse.
package domain
