# Analyse des menaces — fondations

L'analyse couvre le poste de développement, le processus API, le réseau Compose local, PostgreSQL et la CI de contribution. Les profils et les sessions de recette emploient uniquement des données fictives. Aucun cookie WebAurion ni identifiant de connexion ISEN/Microsoft.

## Frontières et scénarios prioritaires

| Actif et menace | Impact | Mesure | Preuve attendue |
| --- | --- | --- | --- |
| Un fichier local active le développement sur un serveur | Exposition de Swagger ou connexion à une mauvaise base | Environnement explicite, fichier lu seulement en dev, écoute locale en dev | Tests de configuration et 404 sur les ressources Swagger en production |
| Un voisin réseau atteint PostgreSQL ou Adminer | Accès aux données ou à une console | Ports publiés sur 127.0.0.1, Adminer facultatif sans secrets, mots de passe locaux aléatoires | Adresse de publication contrôlée en intégration et inspection du profil admin |
| Le terminal remplace les paramètres du volume neuf | Désynchronisation des identifiants ou du port | Variables Compose filtrées et sonde du compte API via le réseau Compose | Rendu comparé en mémoire malgré quatre surcharges et rejet d'un mot de passe erroné via `db` |
| Un fichier de secrets est ajouté de force ou oublié dans le diff | Publication accidentelle | Exclusion des fichiers locaux, contrôle de l'index et analyse des changements avec Gitleaks | Dépôt temporaire avec ajout forcé et secrets synthétiques non suivis, indexés ou modifiés |
| L'API hérite du compte d'initialisation | Altération du schéma ou du registre des migrations | Comptes distincts, révocation des droits publics, contrôle des droits au lancement, aucun DDL intégré à l'API | Refus avant migration, avec CREATEDB et lors d'un CREATE TABLE avec le rôle API |
| Un client transmet un secret ou forge un identifiant | Divulgation dans les journaux ou confusion entre requêtes | Identifiant serveur, motif du routeur, exclusion des chemins bruts, en-têtes et corps, erreurs de connexion génériques | Tests de canaris, erreur d'écriture et requêtes concurrentes |
| Un incident SQL bloque les sondes | Retard du diagnostic ou redémarrages en boucle | Limites de temps HTTP et SQL, sonde de vie indépendante | Horloge de test, annulation, retrait du droit de connexion puis rétablissement |
| Une migration échoue en cours d'exécution | Schéma partiel ou perte de données | Transactions Goose, journal de version, aucune suppression de schéma en cascade, restauration isolée | Migration volontairement invalide, absence de table partielle et de version erronée, restauration vérifiée |
| Une restauration dans une nouvelle base perd les paramètres de la source | Accès public élargi, API ou migrations inopérantes | Provisionnement de la cible isolée avant restauration transactionnelle | Connexions TCP API et migrateur, schéma par défaut, lecture, DDL, restrictions de connexion et de tables temporaires |
| Une PR tente de récupérer des secrets ou d'altérer une livraison | Compromission de la chaîne logicielle | Actions épinglées par SHA, lecture seule, aucun secret de déploiement, tests sur données synthétiques | actionlint, go mod verify, govulncheck, Gitleaks et revue indépendante |

## Limites et conservation

- Les secrets locaux sont réservés au développeur et aux processus qui en ont besoin. Le propriétaire du moteur de conteneurs peut inspecter l'environnement de la base. Ne jamais publier les sorties de Compose contenant des secrets. Supprimer ou renouveler les secrets lors de la mise hors service, après vérification des sauvegardes.
- Les volumes de développement persistent après arrêt. Le propriétaire décide de leur suppression. Les sauvegardes d'intégration disparaissent avec le répertoire temporaire. Après une interruption brutale, vérifier uniquement le projet de test concerné avant nettoyage.
- Les journaux sortent sur stdout sans archivage applicatif. L'accès, la rotation et la durée de conservation des journaux centralisés et des sauvegardes devront être validés avant un usage réel.
- Les contrôles de lancement ne constituent pas une analyse exhaustive des privilèges indirects. Le ping de disponibilité ne vérifie ni toutes les permissions ni la version du schéma. Les sondes sont sans authentification. Restreindre leur audience et leur débit en amont avant toute exposition réseau.
- Toute future route métier impose une mise à jour de cette analyse. Vérifier l'identité, l'action et le campus côté serveur, isoler la démonstration du binaire standard et tester les refus. Le rôle global APPEN ne donne aucun droit de validation scolaire.

## Profils du pilote

| Menace | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Jeton volé, expiré ou révoqué | Lecture ou suppression du profil d’un tiers | Empreinte de 32 octets, échéances et version contrôlées dans la transaction. Preuve récente et confirmation pour fermer le compte. Tester deux sessions, le refus après clôture et le refus d’une ancienne preuve. |
| Rôle forgé, changement de campus ou rejeu d’une demande remplacée | Accès à une autre population | Clés JSON exactes, clé étrangère composée, décision réservée à l’opérateur hors API. Tester attribution, retrait, rejet, identité déjà liée, changement de promotion et refus entre campus. |
| Recherche et lien direct incohérents | Divulgation de noms, promotion ou présence d’un compte | Projection SQL commune avant pagination, 404 uniforme, aucune donnée d’authentification. Contrôler les deux pages, les profils masqués et la liste vide. |
| URL d’avatar ou données dans les journaux | Suivi par un tiers, exposition d’un contenu privé | Symboles locaux en liste fermée. Saisie et recherche absentes des journaux HTTP. Vérifier les canaris de recette. Traiter les textes libres comme texte brut côté client. |
| Sondage systématique de pseudos et extraction de l’annuaire | Découverte d’identifiants et collecte excessive | Pages de 100 fiches maximum, quota PostgreSQL par titulaire partagé entre sessions. Tester le dernier essai en collision et la reprise après une minute. Ajouter des protections réseau avant toute exposition. |
| Conflit de pseudo ou panne de l’audit | Identité ambiguë ou écriture non traçable | Contrainte unique et transaction du titulaire. Mettre deux inscriptions en concurrence et retirer temporairement le droit d’écriture du journal sur base jetable. |

Le [protocole de recette](../profils.md) exclut tout acteur réel. Le propriétaire
de la base de test peut forger une attestation ou une session. Son accès doit
rester séparé du rôle HTTP. Un accès SQL direct au rôle applicatif contournerait
les règles de visibilité du serveur. Réserver ses identifiants au service,
limiter les connexions réseau et protéger aussi les journaux PostgreSQL.
L’unicité globale du pseudo implique qu’un refus 409 révèle son indisponibilité.
Aucun autre renseignement sur son titulaire ne doit être communiqué.

## IAM par courriel du pilote

La [PR 2](../iam-email.md) ajoute une frontière entre le client, le serveur,
PostgreSQL et Mailpit. Le collecteur de tests voit les preuves en clair.
L’adresse complète circule uniquement entre client, API et collecteur. L’API
stocke une empreinte HMAC de la boîte avec version de clé, celles des quotas
et de l’OTP, et des empreintes SHA-256 des secrets aléatoires. Les clés restent
hors de la base. Les [tests du parcours](../../tests/integration/email_test.go)
exercent les scénarios suivants sur données synthétiques.

| Scénario | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Renvois en série ou découverte des comptes | Harcèlement, exposition d’une boîte inscrite | Réponse 202 et un même message pour toute adresse admise, y compris si le compte est suspendu. Comparer les contrats de réponse et tester les six dimensions de quota. Les délais sous contention ne sont pas garantis indistinguables. |
| Prélecture du lien ou changement de destinataire | Connexion involontaire ou fuite de preuve | Origine fictive constante, chemin fixe, preuve en fragment, contexte lié et POST confirmé. Vérifier GET et HEAD inertes, refus des redirections, des domaines proches, des entrées ambiguës et du contexte étranger. |
| Rejeu ou course OTP contre lien | Double accès ou reprise du mauvais compte | Verrou de cible puis de compte et de défi, échéances après verrouillage et audit transactionnel. Tester un gagnant unique, les cinq échecs persistés et les deux expirations. |
| Renvoi pendant une panne, échec d’audit ou suppression concurrente | Défi orphelin actif, réouverture de compte | Acceptation SMTP enregistrée avant validation. Un retour tardif ne peut affecter le nouveau défi. Vérifier refus après panne, atomicité et sérialisation contre suppression. |
| Autorité de relais détournée (`IAM_SMTP_CA_FILE`) | Interception des codes de connexion par un faux relais | Réglage de l'opérateur (en production, seul l'environnement injecté compte), chemin absolu et canonique, PEM vérifié au démarrage. Il **remplace** les autorités publiques : réservé à l'instance de développement et à son collecteur, jamais défini en production. Tests : relais refusé sans l'autorité, accepté avec. |
| Substitution de jeton ou élargissement de la continuation | Lecture de l’annuaire, modification de la visibilité ou de l’affiliation | Contexte obligatoire, preuve de cinq minutes, version et suspension recontrôlées, aucun repli sur la session. Refuser les actions hors périmètre et les modifications autres que le pseudo après onboarding. |
| Perte de clé, fuite de données ou copie du collecteur | Doublon de compte, interception des deux preuves | Liaison du jeu de clés vérifiée avant émission et confirmation, lancement explicite hors production, collecte en mémoire locale, canaris dans les journaux. Tester le changement de clé et le refus du pilote en production. |

Le lien et le code utilisent la même boîte. Sa compromission compromet les
deux voies. Le pilote ne prouve aucune identité scolaire et ne délivre aucun
mandat. Protéger les effacements, sauvegardes et accès au poste de test.
Une analyse de latence par état de compte sous charge, la rotation des clés,
le relais TLS et la qualification des domaines restent nécessaires avant tout
usage réel. La vérification de l’appartenance réelle reste fermée.

## IAM en conception

La [PR 1](../iam.md) prépare les frontières client, API, base, relais SMTP et
authentificateur natif décrites dans [l’ADR 0005](../adr/0005-iam-sans-mot-de-passe.md#frontières-et-menaces).
Le [test de contrat](../../tests/httpapi/iam_contract_test.go) vérifie la forme des
échanges fictifs et l’absence de publication des opérations en préparation.
Les contrôles suivants restent à démontrer avec les premiers consommateurs.

| Menace et impact | Contrôle du contrat dès la PR 1 | Test exigé avant activation |
| --- | --- | --- |
| Élévation via le profil ou une session périmée | Champs modifiables fermés, affiliation vérifiée distincte de la demande | PR 3, retirer une attestation pendant un accès, tester changement de campus et révocation contre renouvellement |
| Vol d’une continuation ou d’un jeton | Schémas d’accès distincts, contexte exigé à la finalisation et aucune preuve dans la liste des sessions | PR 3, refuser les substitutions de jetons, la double finalisation et le rejeu de toute génération antérieure |
| Confusion entre connexion et renforcement | Intentions de cérémonie distinctes, UV requise dans les options, assertion structurée | PR 5, refuser un `step_up` sans session, une autre cible, une autre action, une origine incorrecte et une assertion rejouée |
| Prise de contrôle par récupération ou suspension | Demande publique sans privilèges, suspension authentifiée avec version et motif codifié | PR 5, exiger habilitation et UV récente, vérifier les limites du mandat APPEN et interdire la récupération privilégiée par courriel seul |

Avant chaque ouverture, injecter des données sentinelles pour vérifier leur
absence des journaux, de la télémétrie et des erreurs. Définir la purge des
preuves et des quotas, protéger l’audit et vérifier les révocations après
restauration. Aucune durée de conservation réelle n’est approuvée ici.

## Missions et heures

Le [module heures](../heures.md) ajoute un circuit à deux niveaux de revue et un registre des crédits. Les [tests d'intégration](../../tests/integration/hours_test.go) exercent ces scénarios sur une base jetable.

| Menace | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Auto-validation ou double casquette (le valideur du club approuve aussi) | Heures fictives créditées | Contrôle serveur, puis contraintes `CHECK` sur le déclarant et sur la séparation des deux revues. Tester le président déclarant, et le délégué devenu agent. |
| Double approbation ou rejeu concurrent | Crédit multiple | Verrou de ligne, état relu sous verrou, index unique du crédit. Deux approbations simultanées : un 200 et un 409, un seul crédit en base. |
| Correction silencieuse après approbation | Registre irréconciliable | Déclaration approuvée figée par déclencheur, registre et journal sans UPDATE ni DELETE pour l'API, ajustement motivé et solde non négatif. Tester la modification directe refusée en base. |
| Responsable d'un club, agent d'un autre campus ou rôle global | Accès interclub ou intercampus | Prévalidation réservée au président et à ses délégués, approbation à un agent du campus du club, aucun droit implicite APPEN ni BDE. Tester le club B, le campus distant et le compte sans rôle. |
| Délégation abusive ou persistante | Élévation de privilège durable | Le président seul délègue, à un membre de son club, révocable et journalisé. La délégation tombe au départ du club. Tester la révocation immédiate. |
| Fuite d'informations dans l'historique ou les files | Exposition des valideurs ou d'autres étudiants | L'historique du titulaire omet l'acteur, la file de l'agent est limitée à ses campus, et la déclaration d'un tiers renvoie 404. |

Le provisionnement des agents scolaires reste une opération SQL de l'opérateur. Avant tout usage réel, il faudra l'outiller, la tracer côté établissement et la faire valider par l'administration.

## Sessions émises par l'API

Les [sessions](../sessions.md) ouvrent une frontière durable entre l'appareil mobile et l'API. Les [tests d'intégration](../../tests/integration/sessions_test.go) passent par la vraie preuve e-mail.

| Menace | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Vol du jeton de renouvellement | Accès prolongé au compte | Rotation à chaque usage ; un jeton consommé présenté de nouveau révoque la famille et laisse une trace. Tester le rejeu après rotation et la course entre deux renouvellements. |
| Continuation interceptée | Ouverture d'une session par un tiers | Secret de l'appareil initiateur obligatoire, continuation de 5 minutes consommée par la première session. Tester un contexte étranger, l'absence de contexte et une seconde finalisation. |
| Session sans fin | Exposition après perte de l'appareil | Échéance absolue fixée à la connexion et jamais prolongée, déconnexion ciblée ou globale, révocation à la suspension. Tester l'échéance dépassée et la déconnexion d'un autre appareil. |
| Déconnexion d'un tiers | Déni de service | Une session d'un autre compte est introuvable (404). Tester avec un second compte. |
| Activation accidentelle en production | Connexion avec un collecteur local | Mailpit refusé hors dev, `/dev/context` absent de la production, domaines fictifs et origine fictive refusés au démarrage. Tests de configuration. |

Risques restants : le courriel seul ne prouve pas le statut d'étudiant, les comptes privilégiés ont les mêmes durées que les étudiants, et il n'existe aucune limite de débit sur le renouvellement (jetons de 256 bits). À traiter avant tout usage réel.

## Administration globale et déploiement

| Menace | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Deux administrateurs globaux ou compte partagé | Gouvernance contournée | Index unique sur le mandat actif, mandat nominatif, premier mandat par l'opérateur. Tester l'insertion d'un second mandat. |
| Administrateur qui s'octroie un club ou des droits métier | Élévation de privilège | Décision sur sa propre demande interdite (serveur et `CHECK`), aucun rôle de club ni scolaire déduit du mandat. Tester la file du club créé et la file scolaire. |
| Transfert du mandat avec une session volée | Prise de contrôle de la plateforme | Authentification de moins de 5 minutes, successeur attesté, transaction unique et journalisée. Une Passkey reste à exiger. |
| Campus ou rôle forgé dans une demande d'intégration | Club créé hors périmètre | Campus tiré de l'attestation, clés JSON exactes. Tester un `campus_id` refusé par le contrat. |
| Usurpation d'IP derrière le proxy | Contournement des limites d'envoi | `X-Forwarded-For` lu seulement depuis les réseaux de `IAM_TRUSTED_PROXIES`, de droite à gauche. Tests unitaires de `clientIP`. |
| Base exposée ou trafic SQL en clair | Fuite de données | Base sans interface réseau (`Network=none`, `listen_addresses` vide), jointe par un socket Unix partagé avec l'API et le migrateur seulement ; SCRAM pour les deux rôles applicatifs, `postgres` en *peer* uniquement, tout le reste refusé par `pg_hba`. Une base distante exigerait `sslmode=verify-full`. L'API refuse toute autre forme de `DATABASE_URL` en production (tests de configuration). Test de fumée : aucun port ouvert dans le conteneur, superutilisateur refusé depuis un autre UID. |
| Accès au socket de la base depuis l'hôte | Contournement des rôles applicatifs | Seul root sur l'hôte peut lancer un conteneur sous l'UID `postgres` et utiliser l'authentification *peer* ; il contrôle déjà la machine. L'API et le migrateur tournent sous un UID distinct, sans capacité et avec `NoNewPrivileges`. |
| Configuration forgée envoyée au serveur | Prise de contrôle de l'environnement de l'API | La clé SSH n'exécute que `studysen-deploy --config-stdin <version>` ; seules dix clés connues sont acceptées, sans caractère de contrôle, puis validées une à une avant toute écriture ; aucune valeur n'est affichée. Les mots de passe de la base et les clés IAM ne transitent jamais par GitHub. Tests : `tests/deploy/run.sh`. |
| Fichiers de déploiement modifiés en transit | Unités ou scripts malveillants exécutés en root | Fichiers extraits de l'image de migration de la version, publiée par la pipeline avec attestation de provenance ; le redéploiement manuel vérifie l'attestation avant d'agir. |
| Tag de version déplacé ou supprimé | Déploiement d'un code non revu | Tags créés par la pipeline uniquement après une CI réussie sur un commit de `master` et la publication attestée des images ; règles GitHub : création réservée aux administrateurs et à GitHub Actions, tags `v*` immuables ; déploiement soumis à l'approbation de l'environnement `production`. |
| Secrets générés à l'installation exposés | Fuite des mots de passe et clés | `install.sh` tire les secrets de `/dev/urandom`, les écrit par l'entrée standard en `0600` dans un répertoire `0700`, ne les affiche pas et ne les passe jamais en argument ; il ne remplace jamais un fichier existant. Tests : `tests/deploy/install.sh`. |
| Conteneur compromis | Persistance ou mouvement latéral | Image distroless sans shell, utilisateur non root, système de fichiers en lecture seule, aucune capacité, mémoire et PID bornés. |

## Rôles contextualisés

| Menace | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Rôle de bureau valable hors de son club ou du BDE | Accès interclub | Permission évaluée sur la relation `club_members` du club visé, jamais sur le compte. Tester la matrice rôle par rôle et le cumul club + BDE. |
| Mandat échu encore actif | Droits conservés après la fin de fonction | Rôle effectif calculé à chaque lecture ; la présidence n'expire pas. Tester une échéance dépassée : plus de droits, plus dans l'équipe officielle. |
| Second BDE ou BDE doté de rôles de club | Représentation usurpée | Index unique par campus, déclencheur refusant `activity_manager` au BDE. Tester une seconde demande et une écriture directe en base. |
| Référentiel des campus modifié par un tiers | Rattachements frauduleux | Création réservée au mandat global, journalisée, sans modification ni suppression par l'API. |

## Réseau social

| Menace | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Lien direct ou commentaire hors audience | Fuite intercampus ou interpromotion | Une seule règle d'audience SQL pour le fil, les liens, les commentaires, les réactions et les signalements ; 404 uniforme. Tester chaque audience avec des lecteurs de campus et de promotions différents. |
| Publication au nom d'un club ou d'une promotion sans droit | Usurpation d'identité officielle | `club.posts.publish` ou rôle de délégué actif vérifiés à l'écriture, la modification et la suppression ; publieur interne conservé. Tester un membre ordinaire et un délégué révoqué. |
| Audience ou campus forgés | Diffusion hors périmètre | Campus et promotion déduits du serveur, clés JSON exactes, campus visés vérifiés en base. |
| Contournement de la modération | Contenu masqué republié ou modifié | Contenu masqué non modifiable et fermé aux interactions ; décisions journalisées. |
| Modération abusive ou partiale | Censure, conflit d'intérêts | Périmètre limité au campus ou à la promotion, aucune décision sur son propre contenu ou son propre signalement, motif obligatoire, journal. Un recours reste à définir. |
| Inondation ou harcèlement par signalements | Saturation, déni de service | Budgets horaires par compte, un signalement ouvert par contenu et par personne, fil paginé et borné. |

## Sauvegardes et publication

| Menace | Impact | Protection et preuve de recette |
| --- | --- | --- |
| Perte du serveur ou rançongiciel | Perte des données et des heures validées | Sauvegarde nocturne, copie hors serveur chiffrée par restic, rétention de 12 mois, restauration vérifiée chaque semaine sur une base sans réseau. |
| Fuite d'une sauvegarde | Exposition de toutes les données personnelles | Archives locales en `0600`, chiffrement côté serveur avant l'envoi, mot de passe restic conservé hors du serveur. |
| Archive corrompue découverte trop tard | Restauration impossible | Archive relue avant d'être conservée, restauration complète testée chaque semaine. |
| Exposition directe du serveur | Attaques sur 80 et 443, IP connue | Variante Cloudflare Tunnel : aucun port entrant, origine masquée, WAF et anti-DDoS. En contrepartie, Cloudflare voit le trafic en clair : à valider au titre du RGPD. |
| Instance de développement prise pour la production, ou l'inverse | Données réelles dans un environnement moins protégé, ou fuite de la production | Instances séparées : fichiers, unités, réseau, base, tunnel et compte SSH distincts. L'API de développement n'accepte que des domaines fictifs (`etu.dev.studysen.fr`) et ses courriels ne quittent pas le serveur. La clé de la pipeline de développement n'ouvre que `studysen-dev-deploy`. Tests : `tests/deploy/dev.sh` vérifie qu'aucun fichier ni compte de la production n'est touché. |
| Mode développement exposé sur Internet | Swagger, `/dev/context` et collecteur ouverts à tous | L'instance partagée tourne en `APP_ENV=production` (ADR 0004) ; testé par `tests/deploy/dev.sh`. |
| Interface Mailpit de développement | Lecture des codes et connexion à n'importe quel compte de développement | Mot de passe généré sur le serveur, transmis à l'équipe par un canal privé. Risque accepté **parce que** les comptes sont fictifs : aucune vraie adresse ne doit y être utilisée. |
| Déploiement automatique depuis `develop` | Code non publié en ligne sans approbation | Seule l'instance de développement est touchée ; la PR vers `develop` a passé `pr.yml`. Les images `dev-<commit>` sont analysées par Trivy et attestées comme celles de la production. |
