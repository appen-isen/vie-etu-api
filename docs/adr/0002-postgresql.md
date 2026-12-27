# 0002 — PostgreSQL et propriété du schéma

Décision validée pour le développement et les tests.

Conserver PostgreSQL 16 et pgx v5. Les opérations applicatives des fondations sont
l'ouverture du pool, la vérification initiale des droits et la sonde de disponibilité.
Un ORM ou un générateur SQL n'apporterait
aucune requête utile à ce stade.

L'administrateur local prépare les rôles dans une base dédiée. Le propriétaire de migration
`studysen_migrator` gère les versions et crée le schéma `studysen`. Le rôle `studysen_api`
dispose de CONNECT et USAGE. Chaque privilège sur une future table devra être justifié.
Goose est un outil externe, afin de garder les privilèges DDL hors de l'API. Une migration SQL
transactionnelle par version, appliquée explicitement par un seul opérateur. Ne jamais modifier
une version publiée. Une migration non transactionnelle imposerait un nouvel examen.

Sur base jetable, vérifier les droits, la version, la seconde application, l'annulation d'une
migration en erreur et une restauration. Pour revenir en arrière, restaurer d'abord le binaire
compatible. Conserver le schéma additif et interdire tout effacement automatique des données.
