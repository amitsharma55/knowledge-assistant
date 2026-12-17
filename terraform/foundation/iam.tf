# Every IAM role the daily stack needs lives here, so the nightly destroy never
# touches IAM and mornings never wait for new IAM to take effect.

locals {
  bedrock_model_arn_prefix = "arn:${data.aws_partition.current.partition}:bedrock:${var.aws_region}::foundation-model"

  # A cross-region inference profile routes to its foundation model in several
  # regions, so the model is granted in any region -- but only when called
  # through one of these profiles (bedrock:InferenceProfileArn).
  claude_profile_arns = [
    for id in var.chat_api_bedrock_inference_profile_ids :
    "arn:${data.aws_partition.current.partition}:bedrock:${var.aws_region}:${data.aws_caller_identity.current.account_id}:inference-profile/${id}"
  ]
  claude_model_arns = [
    for id in var.chat_api_bedrock_inference_profile_ids :
    "arn:${data.aws_partition.current.partition}:bedrock:*::foundation-model/${replace(id, "/^[a-z]+\\./", "")}"
  ]
  # The answer model streams and pre-counts its prompt near the context limit.
  claude_actions        = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream", "bedrock:CountTokens"]
  managed_policy_prefix = "arn:${data.aws_partition.current.partition}:iam::aws:policy"

  # Pod Identity: roles trust the EKS pods service rather than one cluster's
  # OIDC issuer (IRSA), so they survive the cluster being recreated daily.
  pod_identity_trust = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "pods.eks.amazonaws.com" }
      Action    = ["sts:AssumeRole", "sts:TagSession"]
    }]
  })
}

# ---- EKS ----

resource "aws_iam_role" "eks_cluster" {
  name = "${var.name_prefix}-eks-cluster"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "eks.amazonaws.com" }
      Action    = ["sts:AssumeRole", "sts:TagSession"]
    }]
  })
}

resource "aws_iam_role_policy_attachment" "eks_cluster" {
  role       = aws_iam_role.eks_cluster.name
  policy_arn = "${local.managed_policy_prefix}/AmazonEKSClusterPolicy"
}

resource "aws_iam_role" "eks_node" {
  name = "${var.name_prefix}-eks-node"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "ec2.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "eks_node" {
  for_each = toset([
    "AmazonEKSWorkerNodePolicy",
    "AmazonEKS_CNI_Policy",
    "AmazonEC2ContainerRegistryReadOnly",
  ])

  role       = aws_iam_role.eks_node.name
  policy_arn = "${local.managed_policy_prefix}/${each.value}"
}

# ---- pods ----

resource "aws_iam_role" "chat_api" {
  name               = "${var.name_prefix}-chat-api"
  assume_role_policy = local.pod_identity_trust
}

resource "aws_iam_role_policy" "chat_api" {
  name = "bedrock-and-claude-key"
  role = aws_iam_role.chat_api.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat([
      {
        Sid      = "InvokeConfiguredModels"
        Effect   = "Allow"
        Action   = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]
        Resource = [for id in var.chat_api_bedrock_model_ids : "${local.bedrock_model_arn_prefix}/${id}"]
      },
      {
        Sid    = "ReadStartupSecrets"
        Effect = "Allow"
        Action = "secretsmanager:GetSecretValue"
        Resource = [
          aws_secretsmanager_secret.anthropic.arn,
          aws_secretsmanager_secret.servicenow.arn,
        ]
      },
      {
        Sid      = "UsageRecords"
        Effect   = "Allow"
        Action   = ["dynamodb:PutItem", "dynamodb:Query"]
        Resource = aws_dynamodb_table.usage.arn
      },
      {
        # PutMetricData has no resource ARN; the namespace condition is the
        # only way to keep chat-api out of other metrics.
        Sid       = "UsageMetrics"
        Effect    = "Allow"
        Action    = "cloudwatch:PutMetricData"
        Resource  = "*"
        Condition = { StringEquals = { "cloudwatch:namespace" = local.usage_metric_namespace } }
      },
      {
        # The KB upload review queue: one JSON object per pending upload.
        Sid      = "ReviewQueue"
        Effect   = "Allow"
        Action   = ["s3:GetObject", "s3:PutObject"]
        Resource = "${module.docs_bucket.arn}/review/*"
      },
      {
        # Citations open the document they came from (GET /v1/source). The
        # bucket-wide grant is narrowed per team in chat-api, which serves a
        # key only under the caller's team prefix.
        Sid      = "ReadCorpus"
        Effect   = "Allow"
        Action   = "s3:GetObject"
        Resource = "${module.docs_bucket.arn}/*"
      },
      {
        # Approved uploads go under the team prefix so the reseed indexes them.
        # Put only: chat-api never overwrites or deletes the rest of the corpus.
        Sid      = "PublishUploads"
        Effect   = "Allow"
        Action   = "s3:PutObject"
        Resource = "${module.docs_bucket.arn}/*/uploads/*"
      },
      {
        # Unconditional: with ListBucket S3 answers a missing key with 404, so
        # an unknown or other-team review id is "not found". GetObject carries
        # no s3:prefix, so a prefix condition here turned those into 403s.
        # Exposes key names only, never content.
        Sid      = "ListDocsBucket"
        Effect   = "Allow"
        Action   = "s3:ListBucket"
        Resource = module.docs_bucket.arn
      },
      {
        # Undo a publish when the approval it belonged to did not stick, so a
        # rejected upload is never left where the reseed re-indexes it.
        Sid      = "UnpublishUploads"
        Effect   = "Allow"
        Action   = "s3:DeleteObject"
        Resource = "${module.docs_bucket.arn}/*/uploads/*"
      },
      ], [
      # Present only when an inference profile is configured.
      for st in [{
        Sid      = "InvokeClaudeInferenceProfiles"
        Effect   = "Allow"
        Action   = local.claude_actions
        Resource = local.claude_profile_arns
        },
        {
          Sid       = "ClaudeModelsViaProfile"
          Effect    = "Allow"
          Action    = local.claude_actions
          Resource  = local.claude_model_arns
          Condition = { StringLike = { "bedrock:InferenceProfileArn" = local.claude_profile_arns } }
      }] : st if length(local.claude_profile_arns) > 0
    ])
  })
}

resource "aws_iam_role" "ingestion" {
  name               = "${var.name_prefix}-ingestion"
  assume_role_policy = local.pod_identity_trust
}

resource "aws_iam_role_policy" "ingestion" {
  name = "docs-and-embeddings"
  role = aws_iam_role.ingestion.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "ListDocs"
        Effect   = "Allow"
        Action   = "s3:ListBucket"
        Resource = module.docs_bucket.arn
      },
      {
        Sid      = "ReadDocs"
        Effect   = "Allow"
        Action   = "s3:GetObject"
        Resource = "${module.docs_bucket.arn}/*"
      },
      {
        Sid      = "InvokeEmbeddingModels"
        Effect   = "Allow"
        Action   = "bedrock:InvokeModel"
        Resource = [for id in var.ingestion_bedrock_model_ids : "${local.bedrock_model_arn_prefix}/${id}"]
      },
    ]
  })
}

resource "aws_iam_role" "aws_lb_controller" {
  name               = "${var.name_prefix}-aws-lb-controller"
  assume_role_policy = local.pod_identity_trust
}

# Vendored from the controller release; the file and the controller version the
# daily stack installs change together.
resource "aws_iam_policy" "aws_lb_controller" {
  name        = "${var.name_prefix}-aws-lb-controller"
  description = "AWS Load Balancer Controller permissions, vendored from the controller release"
  policy      = file("${path.module}/${var.lb_controller_policy_file}")
}

resource "aws_iam_role_policy_attachment" "aws_lb_controller" {
  role       = aws_iam_role.aws_lb_controller.name
  policy_arn = aws_iam_policy.aws_lb_controller.arn
}

# ---- OpenSearch ----

# A VPC OpenSearch domain cannot be created without this role, and the account
# does not have it. The EKS, node group, ELB and Auto Scaling service-linked
# roles already exist and are not managed here.
resource "aws_iam_service_linked_role" "opensearch" {
  aws_service_name = "opensearchservice.amazonaws.com"
}
