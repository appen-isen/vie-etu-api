# 0003 — Contrat OpenAPI 3.1

Décision validée. `api/openapi.json` est le contrat de référence, écrit avant les handlers.
L'ancien générateur Swag produisait du Swagger 2.0 et des objets arbitraires. Le JSON permet
d'embarquer directement le fichier dans le binaire et d'en servir les mêmes octets en développement.
Swagger UI 5 embarqué via swgui conserve les URL de documentation locales sans CDN. Les clients
d'outillage limités au format 2.0 doivent être mis à jour.

libopenapi et son validateur restent réservés aux tests du document et des échanges HTTP réels
du routeur. Vérifier également qu'une réponse délibérément incorrecte échoue. Si un consommateur
exige un retour arrière, restaurer ensemble binaire, contrat et outillage correspondants.
Reconsidérer la génération de code uniquement en présence d'un besoin client identifié.
